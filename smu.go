package main

// Minimal AMD SMU (MP1) mailbox driver, same mechanism as ryzenadj:
// SMN registers are reached through the root complex index/data pair
// (0xB8/0xBC) in the PCI config space of device 0000:00:00.0.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pciConfig  = "/sys/bus/pci/devices/0000:00:00.0/config"
	nbIndexReg = 0xB8
	nbDataReg  = 0xBC

	// MP1 messages (Rembrandt and newer, incl. Phoenix/Hawk/Strix/Krackan).
	msgGetSMUVersion = 0x02
	msgStapmLimit    = 0x14 // sustained power, mW
	msgFastLimit     = 0x15 // fast PPT, mW
	msgSlowLimit     = 0x16 // slow PPT, mW
	msgTctlTemp      = 0x19 // temperature target, °C
)

type SMU struct {
	mu            sync.Mutex
	f             *os.File
	msg, rep, arg uint32
	CPU           string
	Version       string
}

func cpuInfo() (name string, family, model int) {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name":
			name = v
		case "cpu family":
			family, _ = strconv.Atoi(v)
		case "model":
			model, _ = strconv.Atoi(v)
		case "processor":
			if v != "0" {
				return
			}
		}
	}
	return
}

func OpenSMU() (*SMU, error) {
	name, fam, model := cpuInfo()
	s := &SMU{CPU: name}
	switch {
	case fam == 0x19 && (model == 0x44 || model >= 0x74 && model <= 0x7F):
		// Rembrandt, Phoenix, Hawk Point
		s.msg, s.rep, s.arg = 0x3B10528, 0x3B10578, 0x3B10998
	case fam == 0x1A && (model == 0x24 || model == 0x60 || model == 0x70):
		// Strix Point, Krackan Point, Strix Halo
		s.msg, s.rep, s.arg = 0x3B10928, 0x3B10978, 0x3B10998
	default:
		return s, fmt.Errorf("unsupported CPU %q (family %#x model %#x)", name, fam, model)
	}
	f, err := os.OpenFile(pciConfig, os.O_RDWR, 0)
	if err != nil {
		return s, fmt.Errorf("open PCI config (need root): %w", err)
	}
	s.f = f
	v, err := s.Send(msgGetSMUVersion, 0)
	if err != nil {
		f.Close()
		s.f = nil
		return s, fmt.Errorf("SMU probe failed: %w", err)
	}
	s.Version = fmt.Sprintf("%d.%d.%d", v>>16&0xFF, v>>8&0xFF, v&0xFF)
	return s, nil
}

func (s *SMU) write(addr, val uint32) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], addr)
	if _, err := s.f.WriteAt(b[:], nbIndexReg); err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(b[:], val)
	_, err := s.f.WriteAt(b[:], nbDataReg)
	return err
}

func (s *SMU) read(addr uint32) (uint32, error) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], addr)
	if _, err := s.f.WriteAt(b[:], nbIndexReg); err != nil {
		return 0, err
	}
	if _, err := s.f.ReadAt(b[:], nbDataReg); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b[:]), nil
}

func (s *SMU) waitReply() (uint32, error) {
	deadline := time.Now().Add(time.Second)
	for {
		r, err := s.read(s.rep)
		if err != nil || r != 0 {
			return r, err
		}
		if time.Now().After(deadline) {
			return 0, errors.New("SMU timeout")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

// Send issues an MP1 message with one argument and returns arg0 of the reply.
func (s *SMU) Send(msg, arg uint32) (uint32, error) {
	if s == nil || s.f == nil {
		return 0, errors.New("SMU not available")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.waitReply(); err != nil { // previous command still busy
		return 0, err
	}
	steps := [][2]uint32{{s.rep, 0}, {s.arg, arg}}
	for i := uint32(1); i < 6; i++ {
		steps = append(steps, [2]uint32{s.arg + 4*i, 0})
	}
	steps = append(steps, [2]uint32{s.msg, msg})
	for _, w := range steps {
		if err := s.write(w[0], w[1]); err != nil {
			return 0, err
		}
	}
	r, err := s.waitReply()
	if err != nil {
		return 0, err
	}
	switch r {
	case 0x01:
	case 0xFE:
		return 0, fmt.Errorf("msg %#x: unknown command", msg)
	case 0xFD, 0xFC:
		return 0, fmt.Errorf("msg %#x: rejected (%#x)", msg, r)
	default:
		return 0, fmt.Errorf("msg %#x: failed (%#x)", msg, r)
	}
	return s.read(s.arg)
}

func (s *SMU) ApplyTDP(t TDPConfig) error {
	var errs []error
	for _, c := range []struct {
		msg uint32
		val uint32
	}{
		{msgStapmLimit, uint32(t.StapmW * 1000)},
		{msgSlowLimit, uint32(t.SlowW * 1000)},
		{msgFastLimit, uint32(t.FastW * 1000)},
		{msgTctlTemp, uint32(t.TctlC)},
	} {
		if _, err := s.Send(c.msg, c.val); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
