package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

type Sensors struct {
	cpu, gpu string
}

func NewSensors() *Sensors {
	return &Sensors{cpu: findHwmon("k10temp"), gpu: findHwmon("amdgpu")}
}

// TempC returns CPU Tctl in °C.
func (s *Sensors) TempC() (float64, error) {
	if s.cpu == "" {
		return 0, fmt.Errorf("k10temp not found")
	}
	v, err := readInt(filepath.Join(s.cpu, "temp1_input"))
	return float64(v) / 1000, err
}

// PackageW returns APU package power (PPT) in watts as reported by amdgpu.
func (s *Sensors) PackageW() float64 {
	if s.gpu == "" {
		return 0
	}
	for _, f := range []string{"power1_input", "power1_average"} {
		if v, err := readInt(filepath.Join(s.gpu, f)); err == nil {
			return float64(v) / 1e6
		}
	}
	return 0
}

// Fan drives the gpd_fan hwmon device (pwm1_enable: 0 full, 1 manual, 2 auto).
type Fan struct {
	dir string
}

func NewFan() (*Fan, error) {
	d := findHwmon("gpdfan", "gpd_fan")
	if d == "" {
		return nil, fmt.Errorf("gpd_fan hwmon not found (modprobe gpd_fan)")
	}
	return &Fan{dir: d}, nil
}

func (f *Fan) RPM() int {
	v, _ := readInt(filepath.Join(f.dir, "fan1_input"))
	return int(v)
}

func (f *Fan) Auto() error {
	return writeInt(filepath.Join(f.dir, "pwm1_enable"), 2)
}

// SetPercent switches to manual mode and sets duty cycle 0–100%.
func (f *Fan) SetPercent(pct int) error {
	en := filepath.Join(f.dir, "pwm1_enable")
	if v, _ := readInt(en); v != 1 {
		if err := writeInt(en, 1); err != nil {
			return err
		}
	}
	return writeInt(filepath.Join(f.dir, "pwm1"), (clamp(pct, 0, 100)*255+50)/100)
}

func clamp(v, lo, hi int) int {
	return max(lo, min(hi, v))
}
