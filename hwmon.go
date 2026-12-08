package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// findHwmon returns the hwmon dir whose name matches one of names.
func findHwmon(names ...string) string {
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, "name"))
		if err != nil {
			continue
		}
		n := strings.TrimSpace(string(b))
		for _, want := range names {
			if n == want {
				return d
			}
		}
	}
	return ""
}

func readInt(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

func writeInt(path string, v int) error {
	return os.WriteFile(path, []byte(strconv.Itoa(v)), 0)
}

// hwdev is a hwmon device found by its name attribute, never by hwmonN index.
// The path is re-resolved whenever an access fails, so late module loading,
// driver rebinds and renumbering after kernel updates are picked up.
type hwdev struct {
	names []string
	dir   string
}

func (h *hwdev) resolve() bool {
	h.dir = findHwmon(h.names...)
	return h.dir != ""
}

func (h *hwdev) read(file string) (int64, error) {
	if h.dir == "" && !h.resolve() {
		return 0, fmt.Errorf("hwmon %q not found", h.names[0])
	}
	v, err := readInt(filepath.Join(h.dir, file))
	if err != nil && h.resolve() {
		v, err = readInt(filepath.Join(h.dir, file))
	}
	return v, err
}

func (h *hwdev) write(file string, v int) error {
	if h.dir == "" && !h.resolve() {
		return fmt.Errorf("hwmon %q not found (is the driver loaded?)", h.names[0])
	}
	err := writeInt(filepath.Join(h.dir, file), v)
	if errors.Is(err, fs.ErrNotExist) && h.resolve() {
		err = writeInt(filepath.Join(h.dir, file), v)
	}
	return err
}

type Sensors struct {
	cpu, gpu hwdev

	// RAPL package energy counter (what btop/turbostat show as CPU power).
	raplDir  string
	raplPrev uint64
	raplT    time.Time
}

func NewSensors() *Sensors {
	return &Sensors{cpu: hwdev{names: []string{"k10temp"}}, gpu: hwdev{names: []string{"amdgpu"}}}
}

// findRapl locates the powercap zone named package-0 (AMD reuses the
// intel-rapl framework; the zone index is not guaranteed).
func findRapl() string {
	dirs, _ := filepath.Glob("/sys/class/powercap/intel-rapl:*")
	for _, d := range dirs {
		if b, err := os.ReadFile(filepath.Join(d, "name")); err == nil && strings.TrimSpace(string(b)) == "package-0" {
			return d
		}
	}
	return ""
}

// RaplW returns average CPU package power since the previous call (RAPL).
// Returns -1 when unavailable (not root, or no powercap).
func (s *Sensors) RaplW() float64 {
	if s.raplDir == "" {
		if s.raplDir = findRapl(); s.raplDir == "" {
			return -1
		}
	}
	v, err := readInt(filepath.Join(s.raplDir, "energy_uj"))
	if err != nil {
		s.raplDir, s.raplT = "", time.Time{}
		return -1
	}
	now, e := time.Now(), uint64(v)
	prev, prevT := s.raplPrev, s.raplT
	s.raplPrev, s.raplT = e, now
	if prevT.IsZero() {
		return -1
	}
	d := e - prev
	if e < prev { // counter wrapped
		m, _ := readInt(filepath.Join(s.raplDir, "max_energy_range_uj"))
		d = uint64(m) - prev + e
	}
	return float64(d) / 1e6 / now.Sub(prevT).Seconds()
}

// TempC returns CPU Tctl in °C.
func (s *Sensors) TempC() (float64, error) {
	v, err := s.cpu.read("temp1_input")
	return float64(v) / 1000, err
}

// PackageW returns APU socket power (PPT) in watts as reported by amdgpu.
// Newer kernels expose power1_input on APUs, older ones power1_average.
func (s *Sensors) PackageW() float64 {
	for _, f := range []string{"power1_input", "power1_average"} {
		if v, err := s.gpu.read(f); err == nil {
			return float64(v) / 1e6
		}
	}
	return 0
}

// Fan drives the gpd_fan hwmon device using the standard hwmon ABI
// (pwm1_enable: 0 full speed, 1 manual, 2 auto).
type Fan struct {
	dev hwdev
}

// NewFan always returns a Fan; the device may appear later (module load).
func NewFan() *Fan {
	return &Fan{dev: hwdev{names: []string{"gpdfan", "gpd_fan"}}}
}

func (f *Fan) RPM() int {
	v, _ := f.dev.read("fan1_input")
	return int(v)
}

func (f *Fan) Auto() error {
	return f.dev.write("pwm1_enable", 2)
}

// SetPercent switches to manual mode and sets duty cycle 0–100%.
func (f *Fan) SetPercent(pct int) error {
	if v, _ := f.dev.read("pwm1_enable"); v != 1 {
		if err := f.dev.write("pwm1_enable", 1); err != nil {
			return err
		}
	}
	return f.dev.write("pwm1", (clamp(pct, 0, 100)*255+50)/100)
}

func clamp(v, lo, hi int) int {
	return max(lo, min(hi, v))
}
