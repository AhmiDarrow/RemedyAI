package main

import (
	"context"
	"fmt"

	"golang.org/x/sys/windows/svc"
)

const serviceName = "RemedyVault"

func serviceProcess(args []string) (bool, error) {
	inside, err := svc.IsWindowsService()
	if err != nil || !inside {
		return inside, err
	}
	if len(args) != 5 || args[0] != "serve" {
		return true, fmt.Errorf("%s service requires the serve command", serviceName)
	}
	return true, svc.Run(serviceName, vaultService{args: args})
}

type vaultService struct {
	args []string
}

func (worker vaultService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, worker.args, func(string) { close(started) })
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
