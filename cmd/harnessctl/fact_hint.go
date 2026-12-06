package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	corev6 "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
)

func runProjectFact(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printProjectFactUsage(stderr)
		return errors.New("project fact command is required")
	}
	if args[0] == "-h" || args[0] == "--help" {
		printProjectFactUsage(stderr)
		return flag.ErrHelp
	}
	switch args[0] {
	case "create":
		return runProjectFactCreate(ctx, options, args[1:], stdout, stderr)
	case "list":
		return runProjectCollection(ctx, options, args[1:], stdout, stderr, "facts")
	default:
		printProjectFactUsage(stderr)
		return fmt.Errorf("unknown project fact command %q", args[0])
	}
}

func runProjectHint(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printProjectHintUsage(stderr)
		return errors.New("project hint command is required")
	}
	if args[0] == "-h" || args[0] == "--help" {
		printProjectHintUsage(stderr)
		return flag.ErrHelp
	}
	switch args[0] {
	case "create":
		return runProjectHintCreate(ctx, options, args[1:], stdout, stderr)
	case "list":
		return runProjectCollection(ctx, options, args[1:], stdout, stderr, "hints")
	default:
		printProjectHintUsage(stderr)
		return fmt.Errorf("unknown project hint command %q", args[0])
	}
}

func runProjectFactCreate(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("fact create", stderr)
	projectID := flags.String("project", "", "project id")
	kind := flags.String("kind", "", "fact kind")
	description := flags.String("description", "", "fact description")
	payloadJSON := flags.String("payload-json", "", "optional JSON payload")
	commandID := flags.String("command-id", "", "idempotency command id")
	expectedText := flags.String("expected-revision", "", "optimistic concurrency revision")
	var evidenceRefs stringList
	flags.Var(&evidenceRefs, "evidence-ref", "evidence reference (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project fact create --project ID --kind KIND --description TEXT [--evidence-ref REF ...] [--payload-json JSON] [--command-id ID] [--expected-revision N]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*projectID) == "" {
		return errors.New("--project is required")
	}
	if strings.TrimSpace(*kind) == "" {
		return errors.New("--kind is required")
	}
	if strings.TrimSpace(*description) == "" {
		return errors.New("--description is required")
	}
	expected, err := parseExpectedRevision(*expectedText, false)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(*commandID)
	if id == "" {
		id = v6config.NewCommandID("fact")
	}
	var payload json.RawMessage
	if strings.TrimSpace(*payloadJSON) != "" {
		if !json.Valid([]byte(*payloadJSON)) {
			return errors.New("--payload-json must be valid JSON")
		}
		payload = json.RawMessage(*payloadJSON)
	}
	request := protocol.FactCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: id, ExpectedRevision: expected},
		FactProposal: protocol.FactProposal{
			Kind: corev6.FactKind(*kind), Description: *description,
			Payload: payload, EvidenceRefs: evidenceRefs,
		},
	}
	if err := request.Validate(); err != nil {
		return fmt.Errorf("validate fact create: %w", err)
	}
	client, err := options.clientFor(stderr, protocol.RoleConsumer, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	result, err := client.CreateFact(ctx, *projectID, request)
	if err != nil {
		return err
	}
	return printWriteResult(stdout, result, options.json)
}

func runProjectHintCreate(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("hint create", stderr)
	projectID := flags.String("project", "", "project id")
	body := flags.String("body", "", "operator hint body")
	commandID := flags.String("command-id", "", "idempotency command id")
	expectedText := flags.String("expected-revision", "", "optimistic concurrency revision")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project hint create --project ID --body TEXT [--command-id ID] [--expected-revision N]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*projectID) == "" {
		return errors.New("--project is required")
	}
	if strings.TrimSpace(*body) == "" {
		return errors.New("--body is required")
	}
	expected, err := parseExpectedRevision(*expectedText, false)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(*commandID)
	if id == "" {
		id = v6config.NewCommandID("hint")
	}
	request := protocol.HintCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: id, ExpectedRevision: expected},
		Body:            *body,
	}
	if err := request.Validate(); err != nil {
		return fmt.Errorf("validate hint create: %w", err)
	}
	client, err := options.clientFor(stderr, protocol.RoleConsumer, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	result, err := client.CreateHint(ctx, *projectID, request)
	if err != nil {
		return err
	}
	return printWriteResult(stdout, result, options.json)
}

func runProjectCollection(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer, collection string) error {
	flags := projectFlagSet(collection, stderr)
	projectID := flags.String("project", "", "project id")
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: harnessctl [global options] project %s --project ID\n", collection)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if strings.TrimSpace(*projectID) == "" {
		return errors.New("--project is required")
	}
	client, err := options.clientFor(stderr)
	if err != nil {
		return err
	}
	switch collection {
	case "facts":
		facts, err := client.ListFacts(ctx, *projectID)
		if err != nil {
			return err
		}
		if options.json {
			return writeIndentedJSON(stdout, facts)
		}
		if len(facts) == 0 {
			fmt.Fprintln(stdout, "no facts")
			return nil
		}
		fmt.Fprintln(stdout, "ID\tKIND\tASSERTED_BY\tCREATED_AT\tDESCRIPTION")
		for _, fact := range facts {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", fact.ID, fact.Kind, fact.AssertedBy, fact.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), fact.Description)
		}
	case "intents":
		intents, err := client.ListIntents(ctx, *projectID)
		if err != nil {
			return err
		}
		if options.json {
			return writeIndentedJSON(stdout, intents)
		}
		if len(intents) == 0 {
			fmt.Fprintln(stdout, "no intents")
			return nil
		}
		fmt.Fprintln(stdout, "ID\tSTATE\tKIND\tACTION\tPRIORITY\tFENCE")
		for _, intent := range intents {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%d\t%d\n", intent.ID, intent.State, intent.Kind, intent.Action, intent.Priority, intent.Fence)
		}
	case "hints":
		hints, err := client.ListHints(ctx, *projectID)
		if err != nil {
			return err
		}
		if options.json {
			return writeIndentedJSON(stdout, hints)
		}
		if len(hints) == 0 {
			fmt.Fprintln(stdout, "no hints")
			return nil
		}
		fmt.Fprintln(stdout, "ID\tSTATE\tAUTHOR\tCREATED_AT\tBODY")
		for _, hint := range hints {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", hint.ID, hint.State, hint.Author, hint.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), hint.Body)
		}
	default:
		return fmt.Errorf("unknown project collection %q", collection)
	}
	return nil
}

func printWriteResult(stdout io.Writer, result protocol.WriteResult, jsonOutput bool) error {
	if jsonOutput {
		return writeIndentedJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "project: %s\nevent_seq: %d\nrevision: %d\nreplayed: %t\n", result.ProjectID, result.EventSeq, result.Revision, result.Replayed)
	return nil
}

func printProjectFactUsage(writer io.Writer) {
	fmt.Fprintln(writer, `Usage: harnessctl [global options] project fact SUBCOMMAND

Subcommands:
  create  append a consumer-authored Fact
  list    list Project Facts`)
}

func printProjectHintUsage(writer io.Writer) {
	fmt.Fprintln(writer, `Usage: harnessctl [global options] project hint SUBCOMMAND

Subcommands:
  create  append an operator Hint
  list    list Project Hints`)
}
