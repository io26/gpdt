package main

import (
	"os"
	"path/filepath"
	"strings"
)

// Battery reads the first power_supply of type Battery (found by type, not
// by name: BATT, BAT0, BAT1 … differ between firmwares).
type Battery struct {
	dir string
}

type BatteryStatus struct {
	Present  bool    `json:"present"`
	Status   string  `json:"status,omitempty"` // Charging | Discharging | Full | Not charging
	Pct      int     `json:"pct"`
	W        float64 `json:"w"`         // charge/discharge power, always ≥ 0
	MinLeft  int     `json:"minLeft"`   // to empty (discharging) or full (charging), -1 unknown
	HealthPc int     `json:"healthPct"` // full / design capacity, 0 unknown
	AC       bool    `json:"ac"`
}

func readStr(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func findPowerSupply(typ string) string {
	dirs, _ := filepath.Glob("/sys/class/power_supply/*")
	for _, d := range dirs {
		if readStr(filepath.Join(d, "type")) == typ && readStr(filepath.Join(d, "present")) != "0" {
			return d
		}
	}
	return ""
}

func acOnline() bool {
	dirs, _ := filepath.Glob("/sys/class/power_supply/*")
	for _, d := range dirs {
		switch readStr(filepath.Join(d, "type")) {
		case "Mains", "USB":
			if readStr(filepath.Join(d, "online")) == "1" {
				return true
			}
		}
	}
	return false
}

func (b *Battery) Read() BatteryStatus {
	if b.dir == "" || readStr(filepath.Join(b.dir, "type")) != "Battery" {
		if b.dir = findPowerSupply("Battery"); b.dir == "" {
			return BatteryStatus{MinLeft: -1}
		}
	}
	f := func(name string) float64 {
		v, err := readInt(filepath.Join(b.dir, name))
		if err != nil {
			return -1
		}
		return float64(v)
	}
	s := BatteryStatus{Present: true, Status: readStr(filepath.Join(b.dir, "status")), MinLeft: -1, AC: acOnline()}
	s.Pct = int(max(f("capacity"), 0))

	// Energy (µWh, µW) when the firmware reports it, else charge (µAh, µA) × voltage.
	now, full, design, pw := f("energy_now"), f("energy_full"), f("energy_full_design"), f("power_now")
	if now < 0 {
		uv := f("voltage_now") / 1e6
		now, full, design = f("charge_now")*uv, f("charge_full")*uv, f("charge_full_design")*uv
		if c := f("current_now"); c >= 0 {
			pw = c * uv
		}
	}
	if pw < 0 { // some firmwares report signed power/current
		pw = -pw
	}
	s.W = round1(pw / 1e6)
	if full > 0 && design > 0 {
		s.HealthPc = int(full/design*100 + 0.5)
	}
	if pw > 1e5 && now >= 0 { // > 0.1 W
		switch s.Status {
		case "Discharging":
			s.MinLeft = int(now / pw * 60)
		case "Charging":
			if full > now {
				s.MinLeft = int((full - now) / pw * 60)
			}
		}
	}
	return s
}
