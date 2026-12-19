package jobs_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

// IsFinal answers "will this failure kill the job?". Fail uses the same rule,
// and the worker uses it to mark the document as failed at the right moment.
func TestIsFinal(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name  string
		job   jobs.Job
		cause error
		want  bool
	}{
		{"a first failure will be retried", jobs.Job{Attempt: 1, MaxAttempts: 5}, boom, false},
		{"a failure before the last attempt will be retried", jobs.Job{Attempt: 4, MaxAttempts: 5}, boom, false},
		{"the last attempt is final", jobs.Job{Attempt: 5, MaxAttempts: 5}, boom, true},
		{"past the last attempt is final", jobs.Job{Attempt: 6, MaxAttempts: 5}, boom, true},
		{"a permanent error is final at once", jobs.Job{Attempt: 1, MaxAttempts: 5}, jobs.ErrPermanent, true},
		{"a wrapped permanent error is final", jobs.Job{Attempt: 1, MaxAttempts: 5}, fmt.Errorf("corrupt: %w", jobs.ErrPermanent), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := jobs.IsFinal(tt.job, tt.cause); got != tt.want {
				t.Fatalf("IsFinal = %v, want %v", got, tt.want)
			}
		})
	}
}
