package view

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/schedule"
)

// ScheduleItem is the typed allowlist for one schedule displayed in Today.
type ScheduleItem struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	When    string `json:"when"`
	LastRun string `json:"lastRun,omitempty"`
	Added   string `json:"added"`
	NextRun string `json:"nextRun,omitempty"`
	Status  string `json:"status"`
}

// CompletedRun is a lightweight record of a past scheduled run.
type CompletedRun struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	When    string `json:"when"`
	At      string `json:"at"`
}

// TodayFeed is the typed allowlist for the Today view.
type TodayFeed struct {
	Since     string         `json:"since"`
	Upcoming  []ScheduleItem `json:"upcoming"`
	Completed []CompletedRun `json:"completed,omitempty"`
	Now       string         `json:"now"`
	Zone      string         `json:"zone"`
}

// maxSchedule caps one schedule file. Real ones are a few hundred bytes.
const maxSchedule = 16 << 10

// LoadSchedules reads the schedules for display. The directory is pinned from / and every
// entry is read with the bounded no-follow regular-file reader, so a symlink, FIFO, device or
// oversized file is skipped instead of followed or blocking. Hidden entries are skipped. A
// schedule is kept only when its name matches its file and its name, project and cadence are
// valid, before any timeline is computed from it.
func LoadSchedules(home string) []schedule.Schedule {
	schedDir, err := openPinnedDir(schedule.Dir(home), true)
	if err != nil {
		return nil
	}
	defer schedDir.Close()
	entries, err := schedDir.readDir(false)
	if err != nil {
		return nil
	}
	var schedules []schedule.Schedule
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !registry.ValidName(name) {
			continue
		}
		file, _, err := schedDir.openRegular(entry.Name(), false)
		if err != nil {
			continue
		}
		data, err := readRegular(file, maxSchedule)
		file.Close()
		if err != nil {
			continue
		}
		var s schedule.Schedule
		if json.Unmarshal(data, &s) != nil || s.Name != name || !registry.ValidName(s.Project) || !schedule.ValidWhen(s.When) {
			continue
		}
		schedules = append(schedules, s)
	}
	sort.Slice(schedules, func(i, j int) bool { return schedules[i].Name < schedules[j].Name })
	return schedules
}

// BuildToday reads all schedules and returns a Today feed with upcoming items at time.Now().
func BuildToday(schedules []schedule.Schedule) TodayFeed {
	return BuildTodayAt(schedules, time.Now())
}

// BuildTodayAt builds a Today feed relative to now (in Europe/Warsaw).
func BuildTodayAt(schedules []schedule.Schedule, now time.Time) TodayFeed {
	warsaw := now.In(schedule.Warsaw)
	feed := TodayFeed{
		Now:  warsaw.Format(time.RFC3339),
		Zone: "Europe/Warsaw",
	}
	// "Since you last looked" is a client-side concern. Set a baseline.
	feed.Since = warsaw.Add(-12 * time.Hour).Format(time.RFC3339)
	for _, sched := range schedules {
		item := ScheduleItem{
			Name:    sched.Name,
			Project: sched.Project,
			When:    sched.When,
			Added:   sched.Added,
		}
		if sched.LastRun != "" {
			item.LastRun = sched.LastRun
		}
		// Compute next run time.
		if next := nextRun(sched, now); !next.IsZero() {
			item.NextRun = next.In(schedule.Warsaw).Format(time.RFC3339)
		}
		item.Status = scheduleStatus(sched, now)
		feed.Upcoming = append(feed.Upcoming, item)
	}
	if feed.Upcoming == nil {
		feed.Upcoming = []ScheduleItem{}
	}
	return feed
}

// scheduleStatus returns a short status label for a schedule.
func scheduleStatus(sched schedule.Schedule, now time.Time) string {
	if sched.LastRun == "" {
		return "pending"
	}
	last, err := time.Parse(time.RFC3339, sched.LastRun)
	if err != nil {
		return "pending"
	}
	if now.Sub(last) < 25*time.Hour {
		return "recent"
	}
	return "due"
}

// nextRun computes the next scheduled run time after now in Europe/Warsaw.
// Supports daily HH:MM, weekly <day> HH:MM, and every Nh (1..24), matching schedule.ValidWhen.
func nextRun(sched schedule.Schedule, now time.Time) time.Time {
	warsaw := schedule.Warsaw
	local := now.In(warsaw)
	fields := strings.Fields(sched.When)
	if len(fields) < 2 {
		return time.Time{}
	}
	switch fields[0] {
	case "daily":
		h, m, ok := parseClock(fields[1])
		if !ok {
			return time.Time{}
		}
		next := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, warsaw)
		if !next.After(local) {
			next = time.Date(local.Year(), local.Month(), local.Day()+1, h, m, 0, 0, warsaw)
		}
		return next
	case "weekly":
		if len(fields) != 3 {
			return time.Time{}
		}
		h, m, ok := parseClock(fields[2])
		if !ok {
			return time.Time{}
		}
		day := dayOf(fields[1])
		if day < 0 {
			return time.Time{}
		}
		for offset := 0; offset <= 7; offset++ {
			candidate := time.Date(local.Year(), local.Month(), local.Day()+offset, h, m, 0, 0, warsaw)
			if candidate.Weekday() == day && candidate.After(local) {
				return candidate
			}
		}
		return time.Time{}
	case "every":
		if len(fields) != 2 || !strings.HasSuffix(fields[1], "h") {
			return time.Time{}
		}
		hours, err := strconv.Atoi(strings.TrimSuffix(fields[1], "h"))
		if err != nil || hours < 1 || hours > 24 {
			return time.Time{}
		}
		for offset := 0; offset <= 1; offset++ {
			for hour := 0; hour < 24; hour += hours {
				candidate := time.Date(local.Year(), local.Month(), local.Day()+offset, hour, 0, 0, 0, warsaw)
				if candidate.After(local) {
					return candidate
				}
			}
		}
		return time.Time{}
	}
	return time.Time{}
}

func parseClock(value string) (int, int, bool) {
	h, rest, ok := strings.Cut(value, ":")
	if !ok {
		return 0, 0, false
	}
	hour := 0
	for _, c := range h {
		if c < '0' || c > '9' {
			return 0, 0, false
		}
		hour = hour*10 + int(c-'0')
	}
	minute := 0
	for _, c := range rest {
		if c < '0' || c > '9' {
			return 0, 0, false
		}
		minute = minute*10 + int(c-'0')
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

var days = map[string]time.Weekday{
	"mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday, "sun": time.Sunday,
}

func dayOf(s string) time.Weekday {
	if d, ok := days[strings.ToLower(s)]; ok {
		return d
	}
	return -1
}
