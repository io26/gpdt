package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type TDPConfig struct {
	Enabled bool    `json:"enabled"`
	StapmW  float64 `json:"stapmW"` // sustained
	SlowW   float64 `json:"slowW"`  // slow PPT (~minutes)
	FastW   float64 `json:"fastW"`  // fast PPT (boost, seconds)
	TctlC   int     `json:"tctlC"`  // temperature target
}

type Point struct {
	T   int `json:"t"`   // °C
	Pct int `json:"pct"` // fan %
}

type FanConfig struct {
	Mode  string  `json:"mode"` // auto | curve | fixed
	Fixed int     `json:"fixed"`
	Curve []Point `json:"curve"`
}

type Config struct {
	TDP TDPConfig `json:"tdp"`
	Fan FanConfig `json:"fan"`
}

func DefaultConfig() Config {
	return Config{
		TDP: TDPConfig{Enabled: false, StapmW: 15, SlowW: 15, FastW: 15, TctlC: 90},
		Fan: FanConfig{Mode: "auto", Fixed: 50, Curve: []Point{
			{40, 0}, {50, 20}, {60, 35}, {70, 55}, {80, 80}, {90, 100},
		}},
	}
}

const (
	minW = 4
	maxW = 40
)

func (c *Config) Validate() error {
	t := &c.TDP
	for _, w := range []float64{t.StapmW, t.SlowW, t.FastW} {
		if w < minW || w > maxW {
			return fmt.Errorf("power limits must be %d–%d W", minW, maxW)
		}
	}
	// Boost limits below sustained make no sense to the SMU.
	t.SlowW = max(t.SlowW, t.StapmW)
	t.FastW = max(t.FastW, t.SlowW)
	if t.TctlC < 60 || t.TctlC > 100 {
		return errors.New("tctl must be 60–100 °C")
	}
	f := &c.Fan
	switch f.Mode {
	case "auto", "curve", "fixed":
	default:
		return fmt.Errorf("unknown fan mode %q", f.Mode)
	}
	f.Fixed = clamp(f.Fixed, 0, 100)
	if len(f.Curve) < 2 || len(f.Curve) > 16 {
		return errors.New("curve needs 2–16 points")
	}
	slices.SortFunc(f.Curve, func(a, b Point) int { return a.T - b.T })
	for i := range f.Curve {
		f.Curve[i].T = clamp(f.Curve[i].T, 20, 105)
		f.Curve[i].Pct = clamp(f.Curve[i].Pct, 0, 100)
	}
	return nil
}

func LoadConfig(path string) Config {
	c := DefaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	if json.Unmarshal(b, &c) != nil || c.Validate() != nil {
		return DefaultConfig()
	}
	return c
}

func SaveConfig(path string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Interp returns the fan % for temperature t (linear between points).
func (f FanConfig) Interp(t float64) int {
	c := f.Curve
	if t <= float64(c[0].T) {
		return c[0].Pct
	}
	for i := 1; i < len(c); i++ {
		a, b := c[i-1], c[i]
		if t <= float64(b.T) {
			if b.T == a.T {
				return b.Pct
			}
			k := (t - float64(a.T)) / float64(b.T-a.T)
			return a.Pct + int(k*float64(b.Pct-a.Pct)+0.5)
		}
	}
	return c[len(c)-1].Pct
}
