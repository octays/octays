//go:build !windows

package workbench

import (
	"strings"
	"testing"

	"octays/internal/ai/agent"
	"octays/internal/ai/llm"
)

// An empty turn the provider cut off at its output limit must say so: the
// model used the whole budget before any prose arrived, so there is nothing to
// show, but it is a truncation and not a failed answer.
func TestEmptyAnswerCutOffAtTheOutputLimitSaysSo(t *testing.T) {
	model := &scriptedModel{turn: func(int, llm.Request) []llm.Event {
		return []llm.Event{{Kind: llm.EventDone, StopReason: "length"}}
	}}
	state, _ := assistantSession(t, model)
	ask(state, "tell me everything", agent.ModeAgent)
	pumpUntil(t, state, "the run to end", func() bool { return state.ai.run == nil })

	truncated := false
	for _, item := range state.ai.items {
		if item.kind != aiNotice {
			continue
		}
		if strings.Contains(item.text, state.messages.AIPanel.AnswerTruncated) {
			truncated = true
		}
		if strings.Contains(item.text, "empty answer") {
			t.Fatalf("the truncation was reported as an empty answer: %q", item.text)
		}
	}
	if !truncated {
		t.Fatalf("no truncation notice: %+v", state.ai.items)
	}
}

// An answer the provider cut off at its output limit must say so: half an
// answer read as the whole of it is how a reply looks like it "stopped".
func TestCutOffAnswerSaysSo(t *testing.T) {
	model := &scriptedModel{turn: func(int, llm.Request) []llm.Event {
		return []llm.Event{
			{Kind: llm.EventText, Text: "Half an answer"},
			{Kind: llm.EventDone, StopReason: "length"},
		}
	}}
	state, _ := assistantSession(t, model)
	ask(state, "tell me everything", agent.ModeAgent)
	pumpUntil(t, state, "the run to end", func() bool { return state.ai.run == nil })

	for _, item := range state.ai.items {
		if item.kind == aiNotice && strings.Contains(item.text, state.messages.AIPanel.AnswerTruncated) {
			return
		}
	}
	t.Fatalf("the cut-off answer was presented as complete: %+v", state.ai.items)
}

func TestContinuedAnswerAppearsAsOneReply(t *testing.T) {
	model := &scriptedModel{turn: func(index int, _ llm.Request) []llm.Event {
		if index == 0 {
			return []llm.Event{{Kind: llm.EventText, Text: "前半"}, {Kind: llm.EventDone, StopReason: "length"}}
		}
		return []llm.Event{{Kind: llm.EventReasoning, Text: "thinking"}, {Kind: llm.EventText, Text: "后半"}}
	}}
	state, _ := assistantSession(t, model)
	ask(state, "tell me everything", agent.ModeAsk)
	pumpUntil(t, state, "the run to end", func() bool { return state.ai.run == nil })

	var replies []string
	for _, item := range state.ai.items {
		if item.kind == aiAssistant {
			replies = append(replies, item.text)
		}
		if item.kind == aiNotice && strings.Contains(item.text, state.messages.AIPanel.AnswerTruncated) {
			t.Fatal("completed answer has a truncation notice")
		}
	}
	if len(replies) != 1 || replies[0] != "前半后半" {
		t.Fatalf("replies = %q", replies)
	}
}
