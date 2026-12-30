package main

import (
	"context"
	"testing"
	"time"
)

// waitForAssistant returns the first assistant-role frame from the channel.
func TestWaitForAssistant_GetsFrame(t *testing.T) {
	ch := make(chan string, 4)
	ch <- "event: message\ndata: {\"role\":\"user\",\"content\":\"hi\"}\n\n"
	ch <- "event: message\ndata: {\"role\":\"assistant\",\"turn_id\":\"t1\",\"content\":\"hello\"}\n\n"

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m, _ := waitForAssistant(ctx, ch, "t1")
	if m == nil {
		t.Fatal("no answer, want the assistant frame")
	}
	if m["role"] != "assistant" {
		t.Errorf("role = %v, want assistant", m["role"])
	}
	if m["content"] != "hello" {
		t.Errorf("content = %v, want hello", m["content"])
	}
}

// waitForAssistant skips non-assistant frames and picks the first assistant one.
func TestWaitForAssistant_SkipsNonAssistant(t *testing.T) {
	ch := make(chan string, 4)
	// Status frames and user frames should be skipped.
	ch <- "event: message\ndata: {\"role\":\"user\"}\n\n"
	ch <- "event: status\ndata: {\"kind\":\"status\"}\n\n"
	ch <- ": ping\n\n" // comment line without data prefix
	ch <- "event: message\ndata: {\"role\":\"assistant\",\"turn_id\":\"t1\",\"id\":\"a1\"}\n\n"

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m, _ := waitForAssistant(ctx, ch, "t1")
	if m == nil {
		t.Fatal("expected assistant frame")
	}
	if m["id"] != "a1" {
		t.Errorf("id = %v, want a1", m["id"])
	}
}

// waitForAssistant returns nothing when context is cancelled.
func TestWaitForAssistant_ContextCancel(t *testing.T) {
	ch := make(chan string) // no frames
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled
	m, ended := waitForAssistant(ctx, ch, "t1")
	if m != nil || ended != "" {
		t.Error("want nothing on cancelled context")
	}
}

// waitForAssistant returns nothing when channel is closed with no assistant frame.
func TestWaitForAssistant_ChannelClose(t *testing.T) {
	ch := make(chan string, 1)
	ch <- "event: message\ndata: {\"role\":\"user\"}\n\n"
	close(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	m, ended := waitForAssistant(ctx, ch, "t1")
	if m != nil || ended != "" {
		t.Error("want nothing when channel closed without assistant frame")
	}
}

// waitForAssistant answers with the turn's own reply: not a progress line, not
// another turn's frame.
func TestWaitForAssistant_SkipsProgressAndOtherTurns(t *testing.T) {
	ch := make(chan string, 4)
	ch <- "event: message\ndata: {\"role\":\"assistant\",\"kind\":\"status\",\"phase\":\"progress\",\"turn_id\":\"t1\"}\n\n"
	ch <- "event: message\ndata: {\"role\":\"assistant\",\"kind\":\"message\",\"turn_id\":\"t0\",\"id\":\"old\"}\n\n"
	ch <- "event: message\ndata: {\"role\":\"assistant\",\"kind\":\"status\",\"phase\":\"final\",\"turn_id\":\"t1\",\"id\":\"failed\"}\n\n"

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m, _ := waitForAssistant(ctx, ch, "t1")
	if m["id"] != "failed" {
		t.Fatalf("got %v; want the final notice of t1", m)
	}
}

// A turn that ends in silence ends the wait with its status. Another turn's end
// and a checkpoint do not.
func TestWaitForAssistant_EndsWithASilentTurn(t *testing.T) {
	ch := make(chan string, 4)
	ch <- "event: round_done\ndata: {\"turn_id\":\"t0\",\"status\":\"error\"}\n\n"
	ch <- "event: round_done\ndata: {\"turn_id\":\"t1\",\"status\":\"checkpoint\"}\n\n"
	ch <- "event: round_done\ndata: {\"turn_id\":\"t1\",\"status\":\"success\"}\n\n"

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m, ended := waitForAssistant(ctx, ch, "t1")
	if m != nil || ended != "success" {
		t.Fatalf("got %v, %q; want no answer and success", m, ended)
	}
}
