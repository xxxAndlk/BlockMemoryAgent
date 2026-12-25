package mcpbridge

import (
	"testing"
)

func TestRewriteDockerFileURL(t *testing.T) {
	cases := []struct {
		name, url, root, want string
		ok                    bool
	}{
		{"basic under root", "file:///D:/WebData/github/BlockMemoryAgent/workspace/games/carrot-fantasy/index.html", "D:/WebData/github/BlockMemoryAgent",
			"file:///workspace/workspace/games/carrot-fantasy/index.html", true},
		{"case insensitive drive", "file:///d:/webdata/github/blockmemoryagent/workspace/a.html", "D:/WebData/github/BlockMemoryAgent",
			"file:///workspace/workspace/a.html", true},
		{"exact root", "file:///D:/repo", "D:/repo", "file:///workspace", true},
		{"sibling prefix must not match", "file:///D:/repo2/index.html", "D:/repo", "", false},
		{"linux path unchanged", "file:///workspace/index.html", "D:/repo", "", false},
		{"outside mount root", "file:///D:/other/x.html", "D:/repo", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := rewriteDockerFileURL(c.url, c.root)
			if ok != c.ok || (ok && got != c.want) {
				t.Fatalf("rewriteDockerFileURL(%q, %q) = %q, %v; want %q, %v", c.url, c.root, got, ok, c.want, c.ok)
			}
		})
	}
}
