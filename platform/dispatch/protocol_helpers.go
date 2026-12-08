package dispatch

import (
	"encoding/json"
	"errors"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

func protocolIntentCreate(commandID, projectID string, from []string, kind core.IntentKind, action string, payload json.RawMessage) protocol.CommandEnvelope {
	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            append([]string(nil), from...),
		Kind:            kind,
		Action:          action,
		Payload:         append(json.RawMessage(nil), payload...),
	}
	return commandEnvelope(protocol.CommandIntentCreate, commandID, projectID, request)
}

func protocolIntentReap(commandID, projectID, reason string) protocol.CommandEnvelope {
	request := protocol.IntentReapRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		Reason:          reason,
	}
	return commandEnvelope(protocol.CommandIntentReap, commandID, projectID, request)
}

func protocolIntentPropose(commandID, projectID string, proposal workercontract.IntentProposal) protocol.CommandEnvelope {
	request := protocol.IntentProposeRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            append([]string(nil), proposal.From...),
		Kind:            proposal.Kind,
		Action:          proposal.Action,
		Payload:         append(json.RawMessage(nil), proposal.Payload...),
		Priority:        proposal.Priority,
		Rationale:       proposal.Rationale,
	}
	return commandEnvelope(protocol.CommandIntentPropose, commandID, projectID, request)
}

func protocolProjectStagnate(commandID, projectID string, from []string, action, reason string) protocol.CommandEnvelope {
	request := protocol.ProjectStagnateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: commandID},
		From:            append([]string(nil), from...),
		Action:          action,
		Reason:          reason,
	}
	return commandEnvelope(protocol.CommandProjectStagnate, commandID, projectID, request)
}

func commandEnvelope(typ protocol.CommandType, commandID, projectID string, body any) protocol.CommandEnvelope {
	encoded, err := json.Marshal(body)
	if err != nil {
		encoded = nil
	}
	return protocol.CommandEnvelope{
		Type:      typ,
		CommandID: commandID,
		ProjectID: projectID,
		Body:      encoded,
	}
}

func isCode(err error, code protocol.ErrorCode) bool {
	var protocolErr protocol.Error
	if errors.As(err, &protocolErr) {
		return protocolErr.Code == code
	}
	var pointer *protocol.Error
	if errors.As(err, &pointer) && pointer != nil {
		return pointer.Code == code
	}
	return false
}

func reasonTrigger(events []core.Event) (uint64, uint64, error) {
	reasonIntents := make(map[string]struct{})
	var latestInfo uint64
	var latestReason uint64
	for _, event := range events {
		switch event.Type {
		case core.EventIntentCreated:
			var payload core.IntentCreatedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return 0, 0, errors.New("decode intent.created while evaluating reason trigger")
			}
			if payload.Intent.Kind == core.IntentReason {
				reasonIntents[payload.Intent.ID] = struct{}{}
				if event.Seq > latestReason {
					latestReason = event.Seq
				}
			}
		case core.EventFactCreated:
			var payload core.FactCreatedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return 0, 0, errors.New("decode fact.created while evaluating reason trigger")
			}
			// A plan records the planning decision itself; waking a fresh reason
			// turn for it would create a planning loop with no new observation.
			if payload.Fact.Kind == core.FactPlan {
				continue
			}
			if event.Seq > latestInfo {
				latestInfo = event.Seq
			}
		case core.EventHintCreated, core.EventProjectReopened:
			if event.Seq > latestInfo {
				latestInfo = event.Seq
			}
		case core.EventIntentConcluded:
			var payload core.IntentConcludedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return 0, 0, errors.New("decode intent.concluded while evaluating reason trigger")
			}
			if event.Seq > latestInfo {
				latestInfo = event.Seq
			}
			if _, ok := reasonIntents[payload.IntentID]; ok && event.Seq > latestReason {
				latestReason = event.Seq
			}
		case core.EventIntentReleased:
			var payload core.IntentReleasedPayload
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return 0, 0, errors.New("decode intent.released while evaluating reason trigger")
			}
			if _, ok := reasonIntents[payload.IntentID]; ok && event.Seq > latestReason {
				latestReason = event.Seq
			}
		}
	}
	return latestInfo, latestReason, nil
}

func withExpectedRevision(envelope protocol.CommandEnvelope, expected uint64) protocol.CommandEnvelope {
	envelope.ExpectedRevision = &expected
	var body map[string]any
	if err := json.Unmarshal(envelope.Body, &body); err != nil || body == nil {
		return envelope
	}
	body["expected_revision"] = expected
	encoded, err := json.Marshal(body)
	if err != nil {
		return envelope
	}
	envelope.Body = encoded
	return envelope
}
