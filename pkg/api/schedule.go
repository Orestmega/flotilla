package api

import (
	"errors"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// ParseSchedule parses a cron job schedule: five cron fields
// ("*/5 * * * *", "0 3 * * 1-5"), a shortcut ("@hourly", "@daily",
// "@weekly", "@monthly", "@yearly") or an interval ("@every 10m").
func ParseSchedule(s string) (cron.Schedule, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("required")
	}
	sched, err := cron.ParseStandard(s)
	if err == nil && sched.Next(time.Now()).IsZero() { // 30 February
		return nil, errors.New("there is no such date")
	}
	return sched, err
}
