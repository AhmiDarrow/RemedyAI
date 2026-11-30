package sysres

import (
	"context"

	"golang.org/x/sys/windows/svc"
)

func RunWindowsService(name string, run func(context.Context, func()) error) (bool, error) {
	inside, err := svc.IsWindowsService()
	if err != nil || !inside {
		return inside, err
	}
	return true, svc.Run(name, windowsService{run: run})
}

type windowsService struct {
	run func(context.Context, func()) error
}

func (worker windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- worker.run(ctx, func() { close(started) })
	}()
	var status svc.Status
	select {
	case <-started:
		status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
		changes <- status
	case <-done:
		return true, 1
	}
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- status
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				if err := <-done; err != nil {
					return true, 1
				}
				return false, 0
			}
		}
	}
}
