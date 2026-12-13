package main

import "testing"

func TestDevSmokeTextIsJSON(t *testing.T) {
	got := devSmokeText(map[string]any{
		"status": 200,
		"method": "initialize",
		"result": map[string]any{"serverInfo": map[string]any{"name": "mcp"}},
		"body":   "<h1>hi</h1>",
	})
	want := `{"body":"<h1>hi</h1>","method":"initialize","result":{"serverInfo":{"name":"mcp"}},"status":200}`
	if got != want {
		t.Fatalf("devSmokeText = %s, want %s", got, want)
	}
}
