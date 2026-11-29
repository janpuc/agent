package ops

import (
	"os"
	"strings"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/schedule"
)

// ScheduleAdd is a timer that agent watch delivers into a project's inbox. When is daily HH:MM,
// weekly mon HH:MM or every Nh, in Europe/Warsaw time.
type ScheduleAdd struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	When    string `json:"when"`
	Text    string `json:"text"`
}

// ScheduleChanged is a schedule that was added or removed.
type ScheduleChanged struct {
	Name    string `json:"name"`
	When    string `json:"when,omitempty"`
	Project string `json:"project,omitempty"`
}

// ScheduleAdd stores one timer. It never replaces an existing one.
func (h Host) ScheduleAdd(in ScheduleAdd) (ScheduleChanged, error) {
	if !registry.ValidName(in.Name) {
		return ScheduleChanged{}, fail(CodeInvalid, "Invalid schedule name: %s", in.Name)
	}
	if !h.owns(in.Project) {
		return ScheduleChanged{}, fail(CodeUnknownProject,
			"A schedule runs where its project does, so %s must be a project of this host", in.Project)
	}
	lifecycle, err := h.Registry.Lifecycle(h.Home, in.Project)
	if err != nil {
		return ScheduleChanged{}, err
	}
	if lifecycle != "active" {
		return ScheduleChanged{}, fail(CodeArchived, "%s: archived, not taking requests", in.Project)
	}
	if !schedule.ValidWhen(in.When) {
		return ScheduleChanged{}, fail(CodeInvalid, "Invalid schedule time, write daily HH:MM, weekly mon HH:MM or every Nh")
	}
	if in.Text == "" {
		return ScheduleChanged{}, fail(CodeInvalid, "A schedule needs text")
	}
	if _, err := os.Stat(schedule.Path(h.Home, in.Name)); err == nil {
		return ScheduleChanged{}, fail(CodeConflict, "%s: schedule exists, remove it first", in.Name)
	}
	err = schedule.Save(h.Home, schedule.Schedule{Name: in.Name, Project: in.Project, When: in.When, Text: in.Text,
		Added: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return ScheduleChanged{}, err
	}
	return ScheduleChanged{Name: in.Name, When: in.When, Project: in.Project}, nil
}

// ScheduleRemove deletes one schedule's timer file. Past deliveries stay in the inboxes.
func (h Host) ScheduleRemove(name string) (ScheduleChanged, error) {
	if !registry.ValidName(name) {
		return ScheduleChanged{}, fail(CodeInvalid, "Invalid schedule name: %s", name)
	}
	if err := schedule.Remove(h.Home, name); err != nil {
		if strings.HasPrefix(err.Error(), "no schedule ") {
			return ScheduleChanged{}, &Error{Code: CodeNotFound, Message: err.Error()}
		}
		return ScheduleChanged{}, err
	}
	return ScheduleChanged{Name: name}, nil
}
