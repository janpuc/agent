package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/janpuc/agent/internal/jobs"
	"github.com/janpuc/agent/internal/ops"
)

// jobEntry runs agent job run, ls, cancel and --drain on an execution host.
func jobEntry(h ops.Host, args []string) error {
	if len(args) == 0 {
		return errors.New(jobs.Usage)
	}
	switch args[0] {
	case "run":
		run, err := jobs.ParseRun(args[1:])
		if err != nil {
			return err
		}
		queued, err := execute[jobs.Queued](h, callerFromEnv(), "job.run", run)
		if err != nil {
			return err
		}
		return emit(queued, func() { printQueued(queued) })
	case "ls":
		if len(args) != 1 {
			return errors.New("Usage: agent job ls")
		}
		list, err := jobs.List(h.Home)
		if err != nil {
			return err
		}
		if list == nil {
			list = []jobs.Job{}
		}
		return emit(jobList{Jobs: list}, func() { printJobs(list) })
	case "cancel":
		if len(args) != 2 {
			return errors.New("Usage: agent job cancel <id>")
		}
		job, err := execute[jobs.Job](h, callerFromEnv(), "job.cancel", ops.JobRef{ID: args[1]})
		if err != nil {
			return err
		}
		return emit(job, func() { fmt.Printf("Job %s cancelled\n", job.ID) })
	case "--drain":
		return jobs.Drain(h.Registry, h.Home, h.Name, h.Root)
	}
	return errors.New(jobs.Usage)
}

// printQueued tells the session what happens to its job next, so it neither waits nor retries.
func printQueued(queued jobs.Queued) {
	id, worker := queued.ID, queued.Worker
	if queued.Dirty {
		fmt.Printf("Note: %s has uncommitted changes. The job builds commit %s only.\n", queued.Repo, queued.Commit[:12])
	}
	reply := fmt.Sprintf("The result arrives in this session as a reply to %s.", id)
	switch queued.Reach {
	case "online":
		fmt.Printf("Job %s queued for %s, which is online and runs it now. %s Do not wait or poll for it.\n", id, worker, reply)
	case "offline":
		fmt.Printf("%s is offline, which is normal: Jan switches it on when he wants. Job %s is queued and starts by itself once %s is on. "+
			"%s Tell Jan once that the job waits for %s, then go on with other work or stop. "+
			"Do not retry, poll, or build on another machine.\n", worker, id, worker, reply, worker)
	default:
		fmt.Printf("%s answers but refuses jobs: %s. This needs Jan or dotfiles, not a retry. Job %s is queued and starts by itself once it is fixed. "+
			"%s Tell Jan once, quoting that reason, then go on with other work or stop. "+
			"Do not retry, poll, or build on another machine.\n", worker, queued.Reason, id, reply)
	}
}

// printJobs prints one line per job, oldest first.
func printJobs(list []jobs.Job) {
	if len(list) == 0 {
		fmt.Println("No jobs")
	}
	for _, job := range list {
		exit := ""
		if job.Exit != nil {
			exit = fmt.Sprintf(" exit=%d", *job.Exit)
		}
		note := ""
		if job.Note != "" {
			note = " (" + job.Note + ")"
		}
		fmt.Printf("%s %s status=%s%s %s %s@%s %s%s\n", job.ID, job.Worker, job.Status, exit, jobOwner(job), job.Repo,
			job.Commit[:min(12, len(job.Commit))], strings.Join(job.Args, " "), note)
	}
}

func jobOwner(job jobs.Job) string {
	if job.Task != "" {
		return job.Project + "/" + job.Task
	}
	return job.Project
}

type jobList struct {
	Jobs []jobs.Job `json:"jobs"`
}
