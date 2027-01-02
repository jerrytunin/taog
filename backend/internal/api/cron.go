package api

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// CronSchedule represents a parsed 5-field cron expression (minute hour dom month dow).
type CronSchedule struct {
	minutes       [60]bool
	hours         [24]bool
	dom           [32]bool // 1..31
	months        [13]bool // 1..12
	dow           [7]bool  // 0..6 (Sunday = 0)
	domRestricted bool
	dowRestricted bool
}

// ParseCronSchedule parses a standard 5-field cron expression or @hourly/@daily/@weekly/@monthly/@yearly descriptor.
func ParseCronSchedule(expr string) (CronSchedule, error) {
	raw := strings.TrimSpace(expr)
	switch strings.ToLower(raw) {
	case "@hourly":
		raw = "0 * * * *"
	case "@daily", "@midnight":
		raw = "0 0 * * *"
	case "@weekly":
		raw = "0 0 * * 0"
	case "@monthly":
		raw = "0 0 1 * *"
	case "@yearly", "@annually":
		raw = "0 0 1 1 *"
	}
	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return CronSchedule{}, fmt.Errorf("expected 5 cron fields, got %d", len(fields))
	}
	var out CronSchedule
	if _, err := parseCronField(fields[0], 0, 59, out.minutes[:], false); err != nil {
		return CronSchedule{}, fmt.Errorf("minute field: %w", err)
	}
	if _, err := parseCronField(fields[1], 0, 23, out.hours[:], false); err != nil {
		return CronSchedule{}, fmt.Errorf("hour field: %w", err)
	}
	domStar, err := parseCronField(fields[2], 1, 31, out.dom[:], false)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("day-of-month field: %w", err)
	}
	if _, err := parseCronField(fields[3], 1, 12, out.months[:], false); err != nil {
		return CronSchedule{}, fmt.Errorf("month field: %w", err)
	}
	dowStar, err := parseCronField(fields[4], 0, 7, out.dow[:], true)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("day-of-week field: %w", err)
	}
	out.domRestricted = !domStar
	out.dowRestricted = !dowStar
	return out, nil
}

func parseCronField(field string, minVal, maxVal int, dst []bool, foldSevenToZero bool) (isAny bool, err error) {
	if field == "*" {
		for i := minVal; i <= maxVal; i++ {
			idx := i
			if foldSevenToZero && idx == 7 {
				idx = 0
			}
			dst[idx] = true
		}
		return true, nil
	}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		if part == "" {
			return false, fmt.Errorf("empty list element")
		}
		rangeExpr, stepExpr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepExpr)
			if err != nil || n <= 0 {
				return false, fmt.Errorf("invalid step %q", stepExpr)
			}
			step = n
		}

		var start, end int
		switch {
		case rangeExpr == "*":
			start, end = minVal, maxVal
		case strings.Contains(rangeExpr, "-"):
			aStr, bStr, _ := strings.Cut(rangeExpr, "-")
			a, err := strconv.Atoi(aStr)
			if err != nil {
				return false, fmt.Errorf("invalid range start %q", aStr)
			}
			b, err := strconv.Atoi(bStr)
			if err != nil {
				return false, fmt.Errorf("invalid range end %q", bStr)
			}
			if a < minVal || b > maxVal || a > b {
				return false, fmt.Errorf("range %d-%d out of [%d,%d]", a, b, minVal, maxVal)
			}
			start, end = a, b
		default:
			v, err := strconv.Atoi(rangeExpr)
			if err != nil || v < minVal || v > maxVal {
				return false, fmt.Errorf("value %q out of [%d,%d]", rangeExpr, minVal, maxVal)
			}
			start = v
			if hasStep {
				end = maxVal
			} else {
				end = v
			}
		}

		for i := start; i <= end; i += step {
			idx := i
			if foldSevenToZero && idx == 7 {
				idx = 0
			}
			dst[idx] = true
		}
	}
	return false, nil
}

// Matches reports whether t satisfies the schedule at minute precision.
func (c CronSchedule) Matches(t time.Time) bool {
	if !c.minutes[t.Minute()] || !c.hours[t.Hour()] || !c.months[int(t.Month())] {
		return false
	}
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if c.domRestricted && c.dowRestricted {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// StartScheduler starts the background cron loop once; it stops when Shutdown cancels baseCtx.
func (s *Server) StartScheduler() {
	s.schedOnce.Do(func() {
		s.schedWG.Add(1)
		go func() {
			defer s.schedWG.Done()
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-s.baseCtx.Done():
					return
				case now := <-ticker.C:
					s.TickScheduler(now)
				}
			}
		}()
	})
}

// TickScheduler evaluates every enabled source's cron_schedule against now's minute and triggers
// scans at most once per (source, schedule, minute). Returns the number of scans started.
func (s *Server) TickScheduler(now time.Time) int {
	if s.baseCtx.Err() != nil {
		return 0
	}
	minute := now.Truncate(time.Minute)
	sources, err := s.store.ListSources(s.baseCtx)
	if err != nil {
		slog.Error("cron scheduler failed to list sources", "err", err)
		return 0
	}
	triggered := 0
	for _, src := range sources {
		if !src.Enabled || strings.TrimSpace(src.CronSchedule) == "" {
			continue
		}
		sched, err := ParseCronSchedule(src.CronSchedule)
		if err != nil {
			slog.Warn("skipping invalid cron_schedule", "source_id", src.ID, "schedule", src.CronSchedule, "err", err)
			continue
		}
		if !sched.Matches(minute) {
			continue
		}
		key := fmt.Sprintf("%s@%d", src.CronSchedule, minute.Unix()/60)
		s.cronMu.Lock()
		alreadyRan := s.lastCron[src.ID] == key
		if !alreadyRan {
			s.lastCron[src.ID] = key
		}
		s.cronMu.Unlock()
		if alreadyRan {
			continue
		}
		if _, err := s.startSourceScan(s.baseCtx, src.ID, false); err == nil {
			triggered++
			slog.Info("scheduled cron scan started", "source_id", src.ID, "name", src.Name, "schedule", src.CronSchedule)
		}
	}
	return triggered
}
