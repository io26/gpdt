package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/index.html
var indexHTML []byte

//go:embed gpdt.svg
var iconSVG []byte

const histLen = 180 // seconds of history kept for the UI graphs

type Sample struct {
	T   float64 `json:"t"`   // °C
	W   float64 `json:"w"`   // socket power (PPT, what the limits control)
	C   float64 `json:"c"`   // CPU package power (RAPL, what btop shows), -1 if n/a
	Fan int     `json:"fan"` // %
	B   float64 `json:"b"`   // battery charge/discharge power, -1 without battery
}

type Status struct {
	CPU        string        `json:"cpu"`
	SMU        string        `json:"smu"`
	TDPError   string        `json:"tdpError,omitempty"`
	FanError   string        `json:"fanError,omitempty"`
	TempC      float64       `json:"tempC"`
	PackageW   float64       `json:"packageW"`
	RaplW      float64       `json:"raplW"`
	RPM        int           `json:"rpm"`
	FanPct     int           `json:"fanPct"` // -1 when EC controls the fan
	Battery    BatteryStatus `json:"battery"`
	TDPApplied string        `json:"tdpApplied,omitempty"`
	History    []Sample      `json:"history"`
}

type Daemon struct {
	mu      sync.Mutex
	cfgPath string
	cfg     Config
	st      Status
	smu     *SMU
	fan     *Fan
	sens    *Sensors
	bat     Battery
	smoothT float64
	fanPct  int
	fanMode string
	dirty   chan struct{}
}

func (d *Daemon) applyTDP() {
	d.mu.Lock()
	t := d.cfg.TDP
	d.mu.Unlock()
	if !t.Enabled || d.smu == nil || d.smu.f == nil {
		return
	}
	err := d.smu.ApplyTDP(t)
	d.mu.Lock()
	if err != nil {
		d.st.TDPError = err.Error()
	} else {
		d.st.TDPError = ""
		d.st.TDPApplied = time.Now().Format(time.TimeOnly)
	}
	d.mu.Unlock()
}

func (d *Daemon) tickFan() {
	t, err := d.sens.TempC()
	if err != nil {
		return
	}
	if d.smoothT == 0 {
		d.smoothT = t
	}
	d.smoothT += 0.35 * (t - d.smoothT) // EMA to ignore short spikes

	d.mu.Lock()
	fc := d.cfg.Fan
	d.mu.Unlock()

	pct := -1
	if d.fan != nil {
		var err error
		switch fc.Mode {
		case "auto":
			if d.fanMode != "auto" {
				err = d.fan.Auto()
			}
		case "fixed":
			pct = fc.Fixed
		case "curve":
			target := fc.Interp(d.smoothT)
			pct = target
			if d.fanMode == "curve" && target < d.fanPct {
				pct = max(target, d.fanPct-2) // ramp down gently, up immediately
			}
		}
		if pct >= 0 && (pct != d.fanPct || d.fanMode != fc.Mode) {
			err = d.fan.SetPercent(pct)
		}
		d.fanMode, d.fanPct = fc.Mode, pct
		d.mu.Lock()
		d.st.FanError = ""
		if err != nil {
			d.st.FanError = err.Error()
			d.fanMode = "" // retry next tick
		}
		d.mu.Unlock()
	}

	w, c := d.sens.PackageW(), d.sens.RaplW()
	if c >= 0 {
		c = round1(c)
	}
	rpm := 0
	if d.fan != nil {
		rpm = d.fan.RPM()
	}
	bs := d.bat.Read()
	bw := -1.0
	if bs.Present {
		bw = bs.W
	}
	d.mu.Lock()
	d.st.TempC, d.st.PackageW, d.st.RaplW, d.st.RPM, d.st.FanPct = round1(t), round1(w), c, rpm, pct
	d.st.Battery = bs
	d.st.History = append(d.st.History, Sample{round1(t), round1(w), c, pct, bw})
	if len(d.st.History) > histLen {
		d.st.History = d.st.History[len(d.st.History)-histLen:]
	}
	d.mu.Unlock()
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func (d *Daemon) Run(ctx context.Context, reapply time.Duration) {
	fanT := time.NewTicker(time.Second)
	tdpT := time.NewTicker(reapply)
	defer fanT.Stop()
	defer tdpT.Stop()
	d.applyTDP()
	for {
		select {
		case <-ctx.Done():
			if d.fan != nil {
				d.fan.Auto() // hand the fan back to the EC
			}
			return
		case <-fanT.C:
			d.tickFan()
		case <-tdpT.C:
			// Firmware (amd_pmf, platform profiles, AC events) resets limits; keep them pinned.
			d.applyTDP()
		case <-d.dirty:
			d.applyTDP()
			d.tickFan()
		}
	}
}

// sameOrigin blocks cross-site and DNS-rebinding requests to the root-owned API.
func sameOrigin(r *http.Request, listen string) bool {
	host := r.Host
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	lh, _, _ := strings.Cut(listen, ":")
	okHost := host == "localhost" || host == "127.0.0.1" || host == "[::1]" || (lh != "" && host == lh)
	if !okHost {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host != r.Host {
			return false
		}
	}
	return true
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8484", "web UI address")
	cfgPath := flag.String("config", "/etc/gpdt.json", "config file")
	reapply := flag.Duration("reapply", 3*time.Second, "TDP re-apply interval")
	daemon := flag.Bool("daemon", false, "run the daemon (no browser/launcher logic)")
	flag.Parse()

	if !*daemon && launcher(*listen) {
		return
	}

	d := &Daemon{cfgPath: *cfgPath, cfg: LoadConfig(*cfgPath), sens: NewSensors(), dirty: make(chan struct{}, 1), fanPct: -1}

	smu, err := OpenSMU()
	d.smu = smu
	d.st.CPU = smu.CPU
	if err != nil {
		d.st.TDPError = err.Error()
		log.Printf("tdp: %v", err)
	} else {
		d.st.SMU = smu.Version
		log.Printf("tdp: %s, SMU %s", smu.CPU, smu.Version)
	}
	d.fan = NewFan()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write(iconSVG)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r, *listen) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		d.mu.Lock()
		b, _ := json.Marshal(struct {
			Config Config `json:"config"`
			Status Status `json:"status"`
		}{d.cfg, d.st})
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("POST /api/config", func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r, *listen) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var c Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&c); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := c.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		d.cfg = c
		d.mu.Unlock()
		if err := SaveConfig(d.cfgPath, c); err != nil {
			log.Printf("save config: %v", err)
		}
		select {
		case d.dirty <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("web UI on http://%s", *listen)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	d.Run(ctx, *reapply)
	srv.Shutdown(context.Background())
}
