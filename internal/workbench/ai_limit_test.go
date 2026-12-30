//go:build !windows

package workbench

import (
	"reflect"
	"strings"
	"testing"

	"octays/internal/ai/agent"
	"octays/internal/ai/llm"
)

// limits lists the output limit each request asked for; zero leaves it to the
// provider.
func limits(requests []llm.Request) []int {
	out := make([]int, len(requests))
	for i, request := range requests {
		out[i] = request.MaxTokens
	}
	return out
}

// A thinking model that used the whole output limit before any prose arrived
// is asked again with more room. When that answers, the thinking of both
// attempts is one block, the reply is one item and there is no notice.
func TestEmptyAnswerCutOffIsAskedAgainWithMoreRoom(t *testing.T) {
	model := &scriptedModel{turn: func(index int, _ llm.Request) []llm.Event {
		if index == 0 {
			return []llm.Event{
				{Kind: llm.EventReasoning, Text: "thinking once"},
				{Kind: llm.EventDone, StopReason: "length", Usage: llm.Usage{OutputTokens: 12288}},
			}
		}
		return []llm.Event{{Kind: llm.EventReasoning, Text: "thinking twice"}, {Kind: llm.EventText, Text: "answer"}}
	}}
	state, _ := assistantSession(t, model)
	ask(state, "tell me everything", agent.ModeAgent)
	pumpUntil(t, state, "the run to end", func() bool { return state.ai.run == nil })

	model.mu.Lock()
	requests := model.requests
	model.mu.Unlock()
	if got := limits(requests); !reflect.DeepEqual(got, []int{0, 24576}) {
		t.Fatalf("requests asked for limits %v, want the provider's own, then 24576", got)
	}
	assertOneReply(t, state, "answer")
	// The header and the question come first.
	items := state.ai.items
	if n := len(items); n < 2 || items[n-2].kind != aiReasoning || items[n-2].text != "thinking oncethinking twice" {
		t.Fatalf("items = %+v, want the thinking of both attempts as one block", items)
	}
}

// The request that continues a cut-off answer asks for more room than the turn
// it continues.
func TestContinuedAnswerAsksForMoreRoom(t *testing.T) {
	model := &scriptedModel{turn: func(index int, _ llm.Request) []llm.Event {
		if index == 0 {
			return []llm.Event{{Kind: llm.EventText, Text: "前半"}, {Kind: llm.EventDone, StopReason: "length", Usage: llm.Usage{OutputTokens: 12288}}}
		}
		return textTurn("后半")
	}}
	state, _ := assistantSession(t, model)
	ask(state, "tell me everything", agent.ModeAsk)
	pumpUntil(t, state, "the run to end", func() bool { return state.ai.run == nil })

	model.mu.Lock()
	requests := model.requests
	model.mu.Unlock()
	if got := limits(requests); !reflect.DeepEqual(got, []int{0, 24576}) {
		t.Fatalf("requests asked for limits %v, want the provider's own, then 24576", got)
	}
	assertOneReply(t, state, "前半后半")
}

// assertOneReply fails unless the panel shows exactly the assistant text want,
// as one reply and with no notice under it.
func assertOneReply(t *testing.T, state *State, want string) {
	t.Helper()
	var replies []string
	for _, item := range state.ai.items {
		switch item.kind {
		case aiAssistant:
			replies = append(replies, item.text)
		case aiNotice:
			t.Fatalf("a finished answer carries a notice: %q", item.text)
		}
	}
	if len(replies) != 1 || replies[0] != want {
		t.Fatalf("replies = %q, want one reply %q", replies, want)
	}
}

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
