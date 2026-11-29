package project

import (
	"fmt"

	"github.com/janpuc/agent/internal/rex"
	"github.com/janpuc/agent/internal/workspace"
)

// StopRunner closes the runner's tab, but only when the process in it is provably its runner or
// an idle shell.
func (h Host) StopRunner(name, folder, session string) error {
	window, err := h.piWindow(session, folder)
	if err != nil {
		return err
	}
	if window == nil {
		return nil
	}
	blocks := windowBlocks(window)
	if len(blocks) > 1 {
		return fmt.Errorf("%s: ambiguous pi tab, not archiving", name)
	}
	if len(blocks) == 0 {
		return nil
	}
	block := blocks[0].ID
	process, err := rex.ProcessOf(session, block)
	if err != nil {
		return err
	}
	child := process.Child
	idle := child != nil && shellNames[child.Name] &&
		process.Foreground != nil && process.Foreground.PID == child.PID
	pid, pidErr := workspace.RunnerPID(folder)
	managed := child != nil && workspace.Running(folder) && pidErr == nil && child.PID == pid
	if child != nil && !idle && !managed {
		return fmt.Errorf("%s: live unmanaged process or unknown runner PID, not archiving", name)
	}
	if child != nil && !idle {
		// Keep an exited terminal in this window so closing its runner cannot remove the pi
		// tab. A later launch can replace it.
		if err := rex.RunBlock(session, block, folder, []string{"--shell=none", "--keep-open", "--", "true"}); err != nil {
			return err
		}
		if err := rex.CloseBlock(session, block); err != nil {
			return err
		}
	}
	return nil
}
