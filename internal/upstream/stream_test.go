package upstream

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamDedupesMirroredReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning\":\"We\",\"reasoning_content\":\"We\"}}]}\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning\":\" need\",\"reasoning_content\":\" need\"}}]}\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Done.\"}}]}\n\n"))
		w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	u := New(srv.URL, "")
	var got []string
	_, _, err := u.Stream(context.Background(), Options{}, func(kind, text string) {
		got = append(got, kind+":"+text)
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	// Mirrored reasoning fields must be emitted once, not twice.
	want := []string{"reasoning:We", "reasoning: need", "content:Done."}
	if len(got) != len(want) {
		t.Fatalf("deltas = %q", got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("delta %d = %q, want %q", i, got[i], w)
		}
	}
}

func TestStreamReasoningOnlyField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// vLLM-style backends only fill "reasoning".
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning\":\"plan\"}}]}\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\n"))
		w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	u := New(srv.URL, "")
	var got []string
	_, _, err := u.Stream(context.Background(), Options{}, func(kind, text string) {
		got = append(got, kind+":"+text)
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	want := []string{"reasoning:plan", "content:answer"}
	if len(got) != len(want) {
		t.Fatalf("deltas = %q", got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("delta %d = %q, want %q", i, got[i], w)
		}
	}
}

// abruptCloseServer hijacks the connection and writes a chunked SSE body
// WITHOUT the terminating chunk, then drops the socket — the classic proxy
// behaviour that surfaces client-side as "unexpected EOF".
func abruptCloseServer(t *testing.T, sse string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("hijack unsupported")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
		fmt.Fprintf(buf, "%x\r\n%s\r\n", len(sse), sse)
		_ = buf.Flush()
		_ = conn.Close() // no terminating 0-chunk
	}))
}

func TestStreamSalvagesUnexpectedEOF(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"deep thought\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\n"
	srv := abruptCloseServer(t, sse)
	defer srv.Close()

	u := New(srv.URL, "")
	var got []string
	usage, _, err := u.Stream(context.Background(), Options{}, func(kind, text string) {
		got = append(got, kind+":"+text)
	})
	if err != nil {
		t.Fatalf("unexpected EOF must be salvaged, got err: %v", err)
	}
	if !usage.Truncated {
		t.Fatal("abrupt close should be marked Truncated")
	}
	joined := strings.Join(got, "|")
	if !strings.Contains(joined, "reasoning:deep thought") || !strings.Contains(joined, "content:answer") {
		t.Fatalf("salvaged deltas = %q", joined)
	}
	if usage.FinishReason != "stop" {
		t.Fatalf("finish = %q, want stop", usage.FinishReason)
	}
}

func TestStreamMultilineDataAndArrayContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// One JSON payload split across two data: lines (valid SSE), then a
		// delta whose content is an array of parts (some gateways do this).
		w.Write([]byte(": keep-alive comment\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\n"))
		w.Write([]byte("data: \"split think\"}}]}\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"part1 \"},{\"type\":\"text\",\"text\":\"part2\"}]}}]}\n\n"))
		w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
		// No [DONE]: clean EOF with a finish_reason is a normal completion.
	}))
	defer srv.Close()

	u := New(srv.URL, "")
	var got []string
	usage, _, err := u.Stream(context.Background(), Options{}, func(kind, text string) {
		got = append(got, kind+":"+text)
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if usage.Truncated {
		t.Fatalf("finish without [DONE] should not be truncated (note %q)", usage.StreamNote)
	}
	joined := strings.Join(got, "|")
	if !strings.Contains(joined, "reasoning:split think") {
		t.Fatalf("multi-line event lost: %q", joined)
	}
	if !strings.Contains(joined, "content:part1 part2") {
		t.Fatalf("array content lost: %q", joined)
	}
}

func TestStreamFinalLineWithoutNewline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"tail\"},\"finish_reason\":\"stop\"}]}")) // no trailing newline
	}))
	defer srv.Close()

	u := New(srv.URL, "")
	var got []string
	if _, _, err := u.Stream(context.Background(), Options{}, func(kind, text string) {
		got = append(got, kind+":"+text)
	}); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(got) != 1 || got[0] != "content:tail" {
		t.Fatalf("unterminated final line lost: %q", got)
	}
}

func TestContextHintFrom(t *testing.T) {
	if n := contextHintFrom([]byte(`{"id":"m1","max_context_length":65536}`)); n != 65536 {
		t.Fatalf("hint = %d", n)
	}
	if n := contextHintFrom([]byte(`{"id":"m1","meta":{"n_ctx_train":131072}}`)); n != 131072 {
		t.Fatalf("meta hint = %d", n)
	}
	if n := contextHintFrom([]byte(`{"id":"m1"}`)); n != 0 {
		t.Fatalf("no hint = %d", n)
	}
}
