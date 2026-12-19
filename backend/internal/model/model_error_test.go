package model

import (
	"context"
	"errors"
	"testing"
)

func TestClassifyModelError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"deadline", context.DeadlineExceeded, ModelErrorTimeout},
		{"canceled", context.Canceled, ModelErrorCanceled},
		{"subscription", errors.New(`400 {"error":{"code":"InvalidSubscription"}}`), ModelErrorSubscription},
		{"auth", errors.New("401 Unauthorized: invalid api key"), ModelErrorAuth},
		{"model missing", errors.New("404 model not found"), ModelErrorModelMissing},
		{"rate", errors.New("429 rate limit exceeded"), ModelErrorRateLimit},
		{"quota", errors.New("insufficient_quota: balance"), ModelErrorRateLimit},
		{"context", errors.New("maximum context length is 8192 tokens"), ModelErrorContext},
		{"address timeout", errors.New("Post https://x: i/o timeout"), ModelErrorTimeout},
		{"network", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), ModelErrorNetwork},
		{"unknown", errors.New("weird provider failure"), ModelErrorUnknown},
	}
	for _, c := range cases {
		if got := ClassifyModelError(c.err); got != c.want {
			t.Fatalf("%s: got %q want %q (err=%v)", c.name, got, c.want, c.err)
		}
	}
}

func TestModelErrorHintNonEmpty(t *testing.T) {
	for _, kind := range []string{
		ModelErrorAuth, ModelErrorSubscription, ModelErrorModelMissing, ModelErrorRateLimit,
		ModelErrorTimeout, ModelErrorCanceled, ModelErrorNetwork, ModelErrorContext,
		ModelErrorConfig, ModelErrorUnknown,
	} {
		if ModelErrorHint(kind) == "" {
			t.Fatalf("kind %q 缺少提示", kind)
		}
	}
	if ModelErrorHint("") == "" {
		t.Fatal("空分类也应有兜底提示")
	}
}
