package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/domains/pentest"
	"github.com/red-copilot/harness/internal/v6client"
	"github.com/red-copilot/harness/internal/v6config"
	"github.com/red-copilot/harness/platform/protocol"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func runProject(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printProjectUsage(stderr)
		return errors.New("project command is required")
	}
	if args[0] == "-h" || args[0] == "--help" {
		printProjectUsage(stderr)
		return flag.ErrHelp
	}
	switch args[0] {
	case "create":
		return runProjectCreate(ctx, options, args[1:], stdout, stderr)
	case "list":
		return runProjectList(ctx, options, args[1:], stdout, stderr)
	case "show":
		return runProjectShow(ctx, options, args[1:], stdout, stderr)
	case "graph":
		return runProjectRaw(ctx, options, args[1:], stdout, stderr, "graph")
	case "events":
		return runProjectEvents(ctx, options, args[1:], stdout, stderr)
	case "facts":
		return runProjectCollection(ctx, options, args[1:], stdout, stderr, "facts")
	case "intents":
		return runProjectCollection(ctx, options, args[1:], stdout, stderr, "intents")
	case "hints":
		return runProjectCollection(ctx, options, args[1:], stdout, stderr, "hints")
	case "fact":
		return runProjectFact(ctx, options, args[1:], stdout, stderr)
	case "hint":
		return runProjectHint(ctx, options, args[1:], stdout, stderr)
	case "verify":
		return runProjectRaw(ctx, options, args[1:], stdout, stderr, "verify")
	case "export":
		return runProjectExport(ctx, options, args[1:], stdout, stderr)
	case "complete":
		return runProjectComplete(ctx, options, args[1:], stdout, stderr)
	case "propose":
		return runProjectPropose(ctx, options, args[1:], stdout, stderr)
	case "reopen":
		return runProjectReopen(ctx, options, args[1:], stdout, stderr)
	case "stop":
		return runProjectAction(ctx, options, args[1:], stdout, stderr, protocol.CommandProjectStop)
	case "resume":
		return runProjectAction(ctx, options, args[1:], stdout, stderr, protocol.CommandProjectResume)
	default:
		printProjectUsage(stderr)
		return fmt.Errorf("unknown project command %q", args[0])
	}
}

func projectFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet("harnessctl project "+name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	return flags
}

func runProjectCreate(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("create", stderr)
	var origin, goal, targetID, targetDescription, targetMetadata string
	var packID, packVersion, commandID, expectedText string
	flags.StringVar(&origin, "origin", "", "authorized origin description")
	flags.StringVar(&goal, "goal", "", "target goal description")
	flags.StringVar(&targetID, "target-id", "", "authorized target id")
	flags.StringVar(&targetDescription, "target-description", "", "authorized target description")
	flags.StringVar(&targetMetadata, "target-metadata", "", "target metadata JSON")
	flags.StringVar(&packID, "pack-id", pentest.ID, "domain pack id")
	flags.StringVar(&packVersion, "pack-version", pentest.Version, "domain pack version")
	flags.StringVar(&commandID, "command-id", "", "idempotency command id")
	flags.StringVar(&expectedText, "expected-revision", "", "optimistic concurrency revision")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project create --origin TEXT --goal TEXT --target-id ID --target-description TEXT [options]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"origin": origin, "goal": goal, "target-id": targetID, "target-description": targetDescription,
		"pack-id": packID, "pack-version": packVersion,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("--%s is required", name)
		}
	}
	expected, err := parseExpectedRevision(expectedText, false)
	if err != nil {
		return err
	}
	id := commandID
	if strings.TrimSpace(id) == "" {
		id = v6config.NewCommandID("create")
	}
	request := protocol.ProjectCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: id, ExpectedRevision: expected},
		Origin:          protocol.Origin{Description: origin},
		Goal:            protocol.Goal{Description: goal},
		Target: protocol.Target{
			ID: targetID, Description: targetDescription, Metadata: json.RawMessage(targetMetadata),
		},
		Pack: protocol.Pack{ID: packID, Version: packVersion},
	}
	if len(request.Target.Metadata) == 0 {
		request.Target.Metadata = nil
	}
	client, err := options.clientFor(stderr, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	return executeAndPrint(ctx, client, protocol.CommandProjectCreate, "", request, stdout, options.json)
}

func runProjectList(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("list", stderr)
	limit := flags.Int("limit", 100, "maximum projects")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project list [--limit N]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if *limit <= 0 || *limit > 1000 {
		return errors.New("--limit must be between 1 and 1000")
	}
	client, err := options.clientFor(stderr)
	if err != nil {
		return err
	}
	projects, err := client.ListProjectViews(ctx, *limit)
	if err != nil {
		return err
	}
	if options.json {
		return writeIndentedJSON(stdout, projects)
	}
	if len(projects) == 0 {
		fmt.Fprintln(stdout, "no projects")
		return nil
	}
	fmt.Fprintln(stdout, "ID\tSTATUS\tPACK\tREVISION\tREOPENS")
	for _, project := range projects {
		fmt.Fprintf(stdout, "%s\t%s\t%s@%s\t%d\t%d\n", project.ID, project.Status, project.Pack.ID, project.Pack.Version, project.Revision, project.ReopenCount)
	}
	return nil
}

func runProjectShow(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("show", stderr)
	projectID := flags.String("project", "", "project id")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project show --project ID")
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
	project, err := client.GetProjectView(ctx, *projectID)
	if err != nil {
		return err
	}
	if options.json {
		return writeIndentedJSON(stdout, project)
	}
	fmt.Fprintf(stdout, "project: %s\nstatus: %s\npack: %s@%s\nrevision: %d\nreopen_count: %d\norigin_fact: %s\ngoal_fact: %s\n",
		project.ID, project.Status, project.Pack.ID, project.Pack.Version, project.Revision, project.ReopenCount, project.OriginFactID, project.GoalFactID)
	if project.CompletionIntentID != "" {
		fmt.Fprintf(stdout, "completion_intent: %s\n", project.CompletionIntentID)
	}
	return nil
}

func runProjectRaw(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer, resource string) error {
	flags := projectFlagSet(resource, stderr)
	projectID := flags.String("project", "", "project id")
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: harnessctl [global options] project %s --project ID\n", resource)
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
	path := "/v1/projects/" + url.PathEscape(*projectID) + "/" + resource
	body, _, err := client.GetRaw(ctx, path)
	if err != nil {
		return err
	}
	if options.json {
		return writeRawJSON(stdout, body)
	}
	switch resource {
	case "graph":
		var graph struct {
			ProjectID string `json:"project_id"`
			Revision  uint64 `json:"revision"`
			Nodes     []any  `json:"nodes"`
			Edges     []any  `json:"edges"`
		}
		if err := json.Unmarshal(body, &graph); err != nil {
			return fmt.Errorf("decode graph: %w", err)
		}
		fmt.Fprintf(stdout, "project: %s\nrevision: %d\nnodes: %d\nedges: %d\n", graph.ProjectID, graph.Revision, len(graph.Nodes), len(graph.Edges))
	case "verify":
		var verification struct {
			ProjectID string `json:"project_id"`
			Valid     bool   `json:"valid"`
			Revision  uint64 `json:"revision"`
			HeadSeq   uint64 `json:"head_seq"`
			HeadHash  string `json:"head_hash"`
		}
		if err := json.Unmarshal(body, &verification); err != nil {
			return fmt.Errorf("decode verification: %w", err)
		}
		fmt.Fprintf(stdout, "project: %s\nvalid: %t\nrevision: %d\nhead_seq: %d\nhead_hash: %s\n",
			verification.ProjectID, verification.Valid, verification.Revision, verification.HeadSeq, verification.HeadHash)
	}
	return nil
}

func runProjectEvents(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("events", stderr)
	projectID := flags.String("project", "", "project id")
	after := flags.Uint64("after", 0, "return events after this sequence")
	limit := flags.Int("limit", 200, "maximum events")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project events --project ID [--after N] [--limit N]")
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
	page, err := client.EventPage(ctx, *projectID, *after, *limit)
	if err != nil {
		return err
	}
	if options.json {
		return writeIndentedJSON(stdout, page)
	}
	for _, event := range page.Events {
		fmt.Fprintf(stdout, "%d\t%s\t%s\t%s\n", event.Seq, event.At.Format("2006-01-02T15:04:05Z07:00"), event.Type, event.Actor)
	}
	if page.NextAfter != 0 {
		fmt.Fprintf(stdout, "next_after: %d\n", page.NextAfter)
	}
	return nil
}

func runProjectExport(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("export", stderr)
	projectID := flags.String("project", "", "project id")
	format := flags.String("format", "json", "yaml, json, or timeline")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project export --project ID [--format yaml|json|timeline]")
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
	if *format != "yaml" && *format != "json" && *format != "timeline" {
		return errors.New("--format must be yaml, json, or timeline")
	}
	client, err := options.clientFor(stderr)
	if err != nil {
		return err
	}
	path := "/v1/projects/" + url.PathEscape(*projectID) + "/export?format=" + url.QueryEscape(*format)
	body, _, err := client.GetRaw(ctx, path)
	if err != nil {
		return err
	}
	if *format == "json" {
		return writeRawJSON(stdout, body)
	}
	_, err = stdout.Write(body)
	if err == nil && len(body) > 0 && body[len(body)-1] != '\n' {
		_, err = fmt.Fprintln(stdout)
	}
	return err
}

func runProjectComplete(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("complete", stderr)
	projectID := flags.String("project", "", "project id")
	reason := flags.String("reason", "", "completion rationale")
	commandID := flags.String("command-id", "", "required idempotency command id")
	expectedText := flags.String("expected-revision", "", "required expected project revision")
	var citedFacts stringList
	flags.Var(&citedFacts, "cited-fact", "cited finding fact id (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project complete --project ID --cited-fact ID [--cited-fact ID] --reason TEXT --command-id ID --expected-revision N")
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
	if len(citedFacts) == 0 {
		return errors.New("at least one --cited-fact is required")
	}
	if strings.TrimSpace(*reason) == "" {
		return errors.New("--reason is required")
	}
	if strings.TrimSpace(*commandID) == "" {
		return errors.New("--command-id is required for complete")
	}
	expected, err := parseExpectedRevision(*expectedText, true)
	if err != nil {
		return err
	}
	request := protocol.ProjectCompleteRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: *commandID, ExpectedRevision: expected},
		CitedFacts:      citedFacts,
		Reason:          *reason,
	}
	client, err := options.clientFor(stderr, protocol.RoleConsumer, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	return executeAndPrint(ctx, client, protocol.CommandProjectComplete, *projectID, request, stdout, options.json)
}

// runProjectPropose submits one planner proposal. It is the only route a
// planner token can use; the server still applies the premise gate, the priority
// cap and pending-direction deduplication.
func runProjectPropose(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("propose", stderr)
	projectID := flags.String("project", "", "project id")
	action := flags.String("action", "", "action name declared by the domain pack")
	kind := flags.String("kind", string(core.IntentExplore), "intent kind: explore or reason")
	priority := flags.Int("priority", 0, "priority hint (0..10)")
	payload := flags.String("payload", "", "optional payload JSON")
	rationale := flags.String("rationale", "", "optional rationale recorded in the event")
	commandID := flags.String("command-id", "", "required idempotency command id")
	var from stringList
	flags.Var(&from, "from", "source fact id (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project propose --project ID --from FACT_ID [--from FACT_ID] --action NAME [--kind explore|reason] --command-id ID [--priority N] [--payload JSON] [--rationale TEXT]")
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
	if len(from) == 0 {
		return errors.New("at least one --from fact id is required")
	}
	if strings.TrimSpace(*action) == "" {
		return errors.New("--action is required")
	}
	if strings.TrimSpace(*commandID) == "" {
		return errors.New("--command-id is required for propose")
	}
	request := protocol.IntentProposeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: *commandID},
		From:            from,
		Kind:            core.IntentKind(*kind),
		Action:          *action,
		Rationale:       *rationale,
	}
	if strings.TrimSpace(*payload) != "" {
		if !json.Valid([]byte(*payload)) {
			return errors.New("--payload must be valid JSON")
		}
		request.Payload = json.RawMessage(*payload)
	}
	if *priority != 0 {
		request.Priority = priority
	}
	client, err := options.clientFor(stderr, protocol.RolePlanner, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	return executeAndPrint(ctx, client, protocol.CommandIntentPropose, *projectID, request, stdout, options.json)
}

func runProjectReopen(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer) error {
	flags := projectFlagSet("reopen", stderr)
	projectID := flags.String("project", "", "project id")
	feedback := flags.String("feedback", "", "external correction description")
	reason := flags.String("reason", "", "reopen rationale")
	commandID := flags.String("command-id", "", "required idempotency command id")
	expectedText := flags.String("expected-revision", "", "required expected project revision")
	var evidenceRefs stringList
	flags.Var(&evidenceRefs, "evidence-ref", "feedback evidence reference (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: harnessctl [global options] project reopen --project ID --feedback TEXT --reason TEXT --command-id ID --expected-revision N [--evidence-ref REF]")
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
	if strings.TrimSpace(*feedback) == "" {
		return errors.New("--feedback is required")
	}
	if strings.TrimSpace(*reason) == "" {
		return errors.New("--reason is required")
	}
	if strings.TrimSpace(*commandID) == "" {
		return errors.New("--command-id is required for reopen")
	}
	expected, err := parseExpectedRevision(*expectedText, true)
	if err != nil {
		return err
	}
	request := protocol.ProjectReopenRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: *commandID, ExpectedRevision: expected},
		Feedback:        protocol.Feedback{Description: *feedback, EvidenceRefs: evidenceRefs},
		Reason:          *reason,
	}
	client, err := options.clientFor(stderr, protocol.RoleConsumer, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	return executeAndPrint(ctx, client, protocol.CommandProjectReopen, *projectID, request, stdout, options.json)
}

func runProjectAction(ctx context.Context, options globalOptions, args []string, stdout, stderr io.Writer, typ protocol.CommandType) error {
	name := "stop"
	if typ == protocol.CommandProjectResume {
		name = "resume"
	}
	flags := projectFlagSet(name, stderr)
	projectID := flags.String("project", "", "project id")
	reason := flags.String("reason", "", "action rationale")
	commandID := flags.String("command-id", "", "idempotency command id")
	expectedText := flags.String("expected-revision", "", "optimistic concurrency revision")
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: harnessctl [global options] project %s --project ID --reason TEXT [--command-id ID] [--expected-revision N]\n", name)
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
	if strings.TrimSpace(*reason) == "" {
		return errors.New("--reason is required")
	}
	if strings.TrimSpace(*commandID) == "" {
		*commandID = v6config.NewCommandID(name)
	}
	expected, err := parseExpectedRevision(*expectedText, false)
	if err != nil {
		return err
	}
	request := protocol.ProjectActionRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: *commandID, ExpectedRevision: expected},
		Reason:          *reason,
	}
	client, err := options.clientFor(stderr, protocol.RoleAdmin)
	if err != nil {
		return err
	}
	return executeAndPrint(ctx, client, typ, *projectID, request, stdout, options.json)
}

func executeAndPrint(ctx context.Context, client *v6client.Client, typ protocol.CommandType, projectID string, request any, stdout io.Writer, jsonOutput bool) error {
	result, err := client.ExecuteRequest(ctx, typ, projectID, request)
	if err != nil {
		return err
	}
	return printWriteResult(stdout, result, jsonOutput)
}

func parseExpectedRevision(value string, required bool) (*uint64, error) {
	if strings.TrimSpace(value) == "" {
		if required {
			return nil, errors.New("--expected-revision is required")
		}
		return nil, nil
	}
	revision, err := strconv.ParseUint(value, 10, 64)
	if err != nil || revision == 0 {
		return nil, errors.New("--expected-revision must be a positive integer")
	}
	return &revision, nil
}

func noArgs(flags *flag.FlagSet) error {
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	return nil
}

func writeIndentedJSON(writer io.Writer, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode JSON output: %w", err)
	}
	_, err = fmt.Fprintln(writer, string(body))
	return err
}

func writeRawJSON(writer io.Writer, body []byte) error {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return fmt.Errorf("decode JSON response: %w", err)
	}
	return writeIndentedJSON(writer, value)
}

func printProjectUsage(writer io.Writer) {
	fmt.Fprintln(writer, `Usage: harnessctl [global options] project SUBCOMMAND

Subcommands:
  create    create a Project
  list      list Projects
  show      show one Project
  graph     show the Project graph
  events    list journal events
  facts     list Project Facts
  intents   list Project Intents
  hints     list Project Hints
  fact      create or list Project Facts
  hint      create or list Project Hints
  verify    verify the chain and projection
  export    export a Project
  complete  complete a Project (requires command-id and expected-revision)
  propose   propose one planner direction (planner/admin only)
  reopen    reopen a completed Project (requires command-id and expected-revision)
  stop      stop a Project
  resume    resume a stopped Project`)
}
