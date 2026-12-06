package lease

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Info is the best-effort diagnostic content written by a lease holder. It is
// not used for correctness; the OS lock remains authoritative.
type Info struct {
	Held    bool   `json:"held"`
	PID     int    `json:"pid,omitempty"`
	Host    string `json:"host,omitempty"`
	Started string `json:"started,omitempty"`
}

// ReadInfo reads the diagnostic line next to the lease path. A missing file
// means the lease is not held.
func ReadInfo(path string) Info {
	data, err := os.ReadFile(path)
	if err != nil {
		return Info{}
	}
	info := Info{Held: true}
	for _, field := range strings.Fields(string(data)) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch key {
		case "pid":
			info.PID, _ = strconv.Atoi(value)
		case "host":
			info.Host = value
		case "started":
			info.Started = value
		}
	}
	if info.PID <= 0 {
		// An unreadable diagnostics file does not prove ownership. Keep Held
		// false so health never overstates the lock state.
		return Info{}
	}
	return info
}

// ReadInfoStrict is used by operational diagnostics that want corruption to
// fail closed.
func ReadInfoStrict(path string) (Info, error) {
	info := ReadInfo(path)
	if info.Held && info.PID <= 0 {
		return Info{}, errors.New("lease diagnostic file is malformed")
	}
	if info.Started != "" {
		if _, err := time.Parse(time.RFC3339, info.Started); err != nil {
			return Info{}, fmt.Errorf("lease start time is invalid: %w", err)
		}
	}
	return info, nil
}
