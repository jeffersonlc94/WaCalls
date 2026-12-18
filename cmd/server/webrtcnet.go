package main

import (
	"strconv"
	"strings"
)

// parsePortRange reads "40000-40100"; anything invalid means "any port" (0, 0).
func parsePortRange(s string) (uint16, uint16) {
	lo, hi, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0
	}
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if err1 != nil || err2 != nil || a <= 0 || b < a || b > 65535 {
		return 0, 0
	}
	return uint16(a), uint16(b)
}
