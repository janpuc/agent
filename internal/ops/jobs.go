package ops

import (
	"errors"
	"strings"

	"github.com/janpuc/agent/internal/jobs"
)

// JobRun queues a job on a worker for the caller's project and task. The worker runs an
// executable script committed in the repository at a commit, never a command string.
func (h Host) JobRun(caller Caller, run jobs.Run) (jobs.Queued, error) {
	run.Project, run.Task = caller.Project, caller.Task
	queued, err := jobs.Queue(h.Registry, h.Home, h.Name, h.Root, run)
	if err != nil {
		return jobs.Queued{}, jobError(err)
	}
	return queued, nil
}

// JobCancel cancels a queued job.
func (h Host) JobCancel(id string) (jobs.Job, error) {
	job, err := jobs.Cancel(h.Home, id)
	if err != nil {
		return jobs.Job{}, jobError(err)
	}
	return job, nil
}

// jobError gives the job refusals their codes.
func jobError(err error) error {
	message := err.Error()
	switch {
	case errors.Is(err, jobs.ErrNoSession):
		return &Error{Code: CodeRefused, Message: message}
	case strings.HasPrefix(message, "Usage: "):
		return &Error{Code: CodeUsage, Message: message}
	case strings.HasPrefix(message, "unknown worker "), strings.HasPrefix(message, "no job "):
		return &Error{Code: CodeNotFound, Message: message}
	case strings.HasPrefix(message, "invalid "), strings.Contains(message, " is not a repository of "),
		strings.Contains(message, " is not an executable file committed at "):
		return &Error{Code: CodeInvalid, Message: message}
	case strings.Contains(message, "only a queued job can be cancelled"):
		return &Error{Code: CodeConflict, Message: message}
	}
	return err
}
