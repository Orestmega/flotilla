// Package proctree runs programs together with everything they start.
//
// Ending only the first process is not enough: "npm start", shell scripts
// and "cmd /C" run the real program as a child. It would go on, keep its
// port, and write into the log of its successor.
package proctree

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// outputDelay is how long Run waits for more output after the program has
// ended, if one of its children still has the output open.
const outputDelay = time.Second

// Run runs cmd and waits for it. When ctx is done it ends the whole tree and
// returns the error of ctx. Children that outlive the program end with it.
func Run(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd.WaitDelay = outputDelay
	t, err := Start(cmd)
	if err != nil {
		return err
	}
	defer t.Close()
	keep := context.AfterFunc(ctx, t.Kill)
	err = cmd.Wait()
	if !keep() {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // only a child was still there, the program itself ended well
	}
	return err
}
