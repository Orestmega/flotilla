package api

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// CPU is an amount of CPU in millicores (1000 = one core).
// In manifests it is written as "250m", "0.5" or "2".
type CPU int64

// ParseCPU parses a CPU quantity such as "250m", "0.5" or "2".
func ParseCPU(s string) (CPU, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return 0, nil
	}
	if strings.HasSuffix(s, "m") {
		v, err := strconv.ParseInt(strings.TrimSuffix(s, "m"), 10, 64)
		if err != nil || v < 0 {
			return 0, fmt.Errorf("invalid cpu quantity %q", s)
		}
		return CPU(v), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("invalid cpu quantity %q", s)
	}
	return CPU(math.Round(f * 1000)), nil
}

func (c CPU) String() string {
	if c%1000 == 0 {
		return strconv.FormatInt(int64(c)/1000, 10)
	}
	return strconv.FormatInt(int64(c), 10) + "m"
}

// MarshalJSON encodes the quantity as a string such as "250m".
func (c CPU) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// UnmarshalJSON accepts both strings ("250m") and numbers (0.25).
func (c *CPU) UnmarshalJSON(b []byte) error {
	v, err := ParseCPU(unquote(b))
	if err != nil {
		return err
	}
	*c = v
	return nil
}

// Memory is an amount of memory in bytes.
// In manifests it is written as "128Mi", "1Gi", "500M" or a plain byte count.
type Memory int64

var memorySuffixes = []struct {
	suffix string
	mult   float64
}{
	{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
	{"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
}

// ParseMemory parses a memory quantity such as "128Mi" or "1G".
func ParseMemory(s string) (Memory, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return 0, nil
	}
	mult := 1.0
	num := s
	for _, sfx := range memorySuffixes {
		if strings.HasSuffix(s, sfx.suffix) {
			mult = sfx.mult
			num = strings.TrimSuffix(s, sfx.suffix)
			break
		}
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("invalid memory quantity %q", s)
	}
	return Memory(math.Round(f * mult)), nil
}

func (m Memory) String() string {
	units := []struct {
		suffix string
		size   int64
	}{{"Ti", 1 << 40}, {"Gi", 1 << 30}, {"Mi", 1 << 20}, {"Ki", 1 << 10}}
	v := int64(m)
	if v == 0 {
		return "0"
	}
	for _, u := range units {
		if v%u.size == 0 {
			return strconv.FormatInt(v/u.size, 10) + u.suffix
		}
	}
	return strconv.FormatInt(v, 10)
}

// HumanString renders memory rounded to one decimal, e.g. "1.5Gi".
func (m Memory) HumanString() string {
	v := float64(m)
	for _, u := range []struct {
		s string
		n float64
	}{{"Ti", 1 << 40}, {"Gi", 1 << 30}, {"Mi", 1 << 20}, {"Ki", 1 << 10}} {
		if v >= u.n {
			return strings.TrimSuffix(strconv.FormatFloat(v/u.n, 'f', 1, 64), ".0") + u.s
		}
	}
	return strconv.FormatInt(int64(m), 10)
}

// MarshalJSON encodes the quantity as a string such as "128Mi".
func (m Memory) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }

// UnmarshalJSON accepts both strings ("128Mi") and numbers (134217728).
func (m *Memory) UnmarshalJSON(b []byte) error {
	v, err := ParseMemory(unquote(b))
	if err != nil {
		return err
	}
	*m = v
	return nil
}

// IntOrPercent is either an absolute number ("1") or a percentage ("25%").
type IntOrPercent string

// UnmarshalJSON accepts both numbers and strings.
func (v *IntOrPercent) UnmarshalJSON(b []byte) error {
	*v = IntOrPercent(unquote(b))
	if *v == "null" {
		*v = ""
	}
	return nil
}

// MarshalJSON encodes integers as JSON numbers and percentages as strings.
func (v IntOrPercent) MarshalJSON() ([]byte, error) {
	if n, err := strconv.Atoi(string(v)); err == nil {
		return json.Marshal(n)
	}
	return json.Marshal(string(v))
}

// Resolve converts the value into an absolute number relative to total.
func (v IntOrPercent) Resolve(total int, roundUp bool) (int, error) {
	s := strings.TrimSpace(string(v))
	if s == "" {
		return 0, nil
	}
	if strings.HasSuffix(s, "%") {
		p, err := strconv.Atoi(strings.TrimSuffix(s, "%"))
		if err != nil || p < 0 {
			return 0, fmt.Errorf("invalid percentage %q", s)
		}
		x := float64(total) * float64(p) / 100
		if roundUp {
			return int(math.Ceil(x)), nil
		}
		return int(math.Floor(x)), nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid value %q: must be a non-negative integer or percentage", s)
	}
	return n, nil
}

func unquote(b []byte) string {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			return s
		}
	}
	return string(b)
}
