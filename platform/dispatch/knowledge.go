package dispatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
)

// knowledgeCandidateLimit caps how many entries one prompt may advertise.
const knowledgeCandidateLimit = 3

// knowledgeBlock renders the executable-knowledge block appended to a pack
// prompt. The block is evidence-oriented: it names the entry, its content digest
// and the single command, so a worker can cite what it ran. It never asserts that
// the target is vulnerable.
func knowledgeBlock(pack domain.DomainPack, ctx domain.PromptContext) string {
	base := domain.KnowledgeOf(pack)
	if base == nil {
		return ""
	}
	banners := make([]string, 0, len(ctx.Facts)+1)
	for _, fact := range ctx.Facts {
		banners = append(banners, fact.Description.String())
	}
	banners = append(banners, ctx.Project.Target.Description.String())
	candidates := base.Candidates(banners, knowledgeCandidateLimit)
	if len(candidates) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("\nExecutable knowledge (verified artifact; id + sha256 pin the exact command):\n")
	for _, entry := range candidates {
		fmt.Fprintf(&out, "- id=%s service=%s", entry.ID, entry.Service)
		if entry.VersionPrefix != "" {
			fmt.Fprintf(&out, " version_prefix=%s", entry.VersionPrefix)
		}
		fmt.Fprintf(&out, " sha256=%s\n  cmd: %s\n", entry.CommandDigest(), entry.Command)
	}
	return out.String()
}

// verifyKnowledgePin is the dispatcher's pre-flight check. The authoritative
// check runs in the server's claim transaction; this one only avoids claiming an
// Intent that is certain to be refused.
func verifyKnowledgePin(pack domain.DomainPack, intent core.Intent) error {
	return domain.CheckKnowledgePin(domain.KnowledgeOf(pack), intentPayload(intent))
}

// abandonEnvelope builds an admin abandon command. It carries no lease identity
// because the target Intent is still open.
func abandonEnvelope(commandID, projectID, intentID, reason string) protocol.CommandEnvelope {
	request := protocol.IntentAbandonRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		IntentID:        intentID,
		Reason:          reason,
	}
	return commandEnvelope(protocol.CommandIntentAbandon, commandID, projectID, request)
}

// rejectOpenIntent abandons an open Intent through the admin route, before any
// worker claims it.
func (d *Dispatcher) rejectOpenIntent(ctx context.Context, intent core.Intent, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "dispatcher rejected open intent"
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	request := abandonEnvelope(d.nextCommandID("reject"), intent.ProjectID, intent.ID, reason)
	_, err := d.config.Admin.Execute(releaseCtx, request)
	if err != nil && (isCode(err, protocol.ErrorStaleFence) || isCode(err, protocol.ErrorConflict) || isCode(err, protocol.ErrorNotFound)) {
		return nil
	}
	return err
}
