package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/red-copilot/harness/domains/generic"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/internal/v6client"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/dispatch"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
	workerprocess "github.com/red-copilot/harness/worker/process"
)

func runDispatch(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("harnessctl dispatch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var workerCommands stringList
	var capabilities stringList
	var projects stringList
	flags.Var(&workerCommands, "worker-command", "worker command line (repeatable; one process worker each)")
	flags.Var(&capabilities, "worker-capability", "capability bound to each process worker (repeatable)")
	flags.Var(&projects, "project", "project id to dispatch (repeatable; empty auto-lists)")
	poll := flags.Duration("poll", 500*time.Millisecond, "dispatcher poll interval")
	leaseTTL := flags.Duration("lease-ttl", 30*time.Second, "worker lease TTL")
	heartbeat := flags.Duration("heartbeat", 5*time.Second, "worker heartbeat interval")
	stagnation := flags.Duration("stagnation-window", 30*time.Second, "no-progress window before stagnation")
	once := flags.Bool("once", false, "run one scheduling pass and exit")
	flags.Usage = func() {
		fmt.Fprintln(stderr, `Usage: harnessctl [global options] dispatch --worker-command COMMAND [--worker-command COMMAND] [options]

Each --worker-command is one quoted command line and creates one process worker.
Dispatch requires --token-file with at least one admin and one worker token; workers
are assigned to commands in token-file order.`)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	config, err := v6config.BuildDispatchConfig(workerCommands, capabilities, projects, *poll, *leaseTTL, *heartbeat, *stagnation)
	if err != nil {
		return err
	}
	credentials, err := options.credentials(stderr)
	if err != nil {
		return err
	}
	adminToken, plannerToken, workerTokens := selectDispatchTokens(credentials)
	if adminToken == nil {
		return errors.New("dispatch requires --token-file with at least one admin token")
	}
	if len(workerTokens) < len(config.WorkerCommands) {
		return fmt.Errorf("dispatch has %d worker commands but only %d worker tokens", len(config.WorkerCommands), len(workerTokens))
	}
	adminClient, err := options.clientWithToken(adminToken.Token)
	if err != nil {
		return err
	}
	var plannerClient *v6client.Client
	if plannerToken != nil {
		plannerClient, err = options.clientWithToken(plannerToken.Token)
		if err != nil {
			return err
		}
	} else {
		fmt.Fprintln(stderr, "harnessctl: warning: no planner token; worker intent proposals will be rejected")
	}

	workers := make([]dispatch.Worker, 0, len(config.WorkerCommands))
	seenWorkers := make(map[string]struct{}, len(config.WorkerCommands))
	for i, command := range config.WorkerCommands {
		token := workerTokens[i]
		if _, exists := seenWorkers[token.Actor]; exists {
			return fmt.Errorf("worker actor %q is duplicated; dispatch needs distinct worker tokens", token.Actor)
		}
		seenWorkers[token.Actor] = struct{}{}
		workerClient, err := options.clientWithToken(token.Token)
		if err != nil {
			return err
		}
		processWorker, err := workerprocess.New(command)
		if err != nil {
			return fmt.Errorf("create process worker %d: %w", i, err)
		}
		if err := registerWorker(ctx, workerClient, token.Actor, config.WorkerCapabilities); err != nil {
			return fmt.Errorf("register worker %s: %w", token.Actor, err)
		}
		workers = append(workers, dispatch.Worker{
			ID:           token.Actor,
			Capabilities: append([]string(nil), config.WorkerCapabilities...),
			Client:       workerClient,
			Worker:       processWorker,
		})
	}

	registry, err := newDispatchPackRegistry()
	if err != nil {
		return err
	}
	dispatcher, err := dispatch.New(dispatch.Config{
		Admin:                 adminClient,
		Planner:               plannerClient,
		Packs:                 registry,
		Workers:               workers,
		ProjectIDs:            config.ProjectIDs,
		PollInterval:          config.PollInterval,
		LeaseTTL:              config.LeaseTTL,
		HeartbeatInterval:     config.HeartbeatInterval,
		StagnationWindow:      config.StagnationWindow,
		MaxProjectConcurrency: 4,
		MaxWorkerConcurrency:  1,
		Limits:                workercontract.DefaultLimits(),
		OnError: func(err error) {
			fmt.Fprintf(stderr, "harnessctl: dispatch: %v\n", err)
		},
	})
	if err != nil {
		return fmt.Errorf("create dispatcher: %w", err)
	}
	if *once {
		if err := dispatcher.RunOnce(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stderr, "harnessctl: completed one dispatch pass")
		return nil
	}
	fmt.Fprintf(stderr, "harnessctl: dispatching %d worker(s)\n", len(workers))
	return dispatcher.Run(ctx)
}

func newDispatchPackRegistry() (*domain.Registry, error) {
	registry := domain.NewRegistry()
	for _, pack := range []domain.DomainPack{pentest.New(), generic.New()} {
		if err := registry.Register(pack); err != nil {
			return nil, fmt.Errorf("register %s pack: %w", pack.ID(), err)
		}
	}
	return registry, nil
}

func selectDispatchTokens(credentials []v6config.Token) (*v6config.Token, *v6config.Token, []v6config.Token) {
	var admin, planner *v6config.Token
	workers := make([]v6config.Token, 0)
	for i := range credentials {
		token := credentials[i]
		switch token.Role {
		case protocol.RoleAdmin:
			if admin == nil {
				admin = &credentials[i]
			}
		case protocol.RolePlanner:
			if planner == nil {
				planner = &credentials[i]
			}
		case protocol.RoleWorker:
			workers = append(workers, token)
		}
	}
	return admin, planner, workers
}

func registerWorker(ctx context.Context, client *v6client.Client, actor string, capabilities []string) error {
	commandID := v6config.NewCommandID("register")
	request := protocol.WorkerRegisterRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		WorkerID:        strings.TrimSpace(actor),
		Kind:            "process",
		Capabilities:    append([]string(nil), capabilities...),
	}
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode worker registration: %w", err)
	}
	_, err = client.Execute(ctx, protocol.CommandEnvelope{
		Type:      protocol.CommandWorkerRegister,
		CommandID: commandID,
		Body:      body,
	})
	return err
}
