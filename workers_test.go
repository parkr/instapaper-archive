package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

type funcJob struct {
	fn func() error
}

func (j funcJob) Process() error {
	return j.fn()
}

func TestJobQueueImmediateStartStop(t *testing.T) {
	for i := 0; i < 200; i++ {
		q := NewJobQueue(4)
		q.Start()
		if err := q.Stop(); err != nil {
			t.Fatalf("iteration %d: unexpected error: %v", i, err)
		}
	}
}

func TestJobQueueClampsNonPositiveMaxWorkers(t *testing.T) {
	for _, maxWorkers := range []int{0, -5} {
		q := NewJobQueue(maxWorkers)
		q.Start()

		var ran atomic.Int64
		for i := 0; i < 3; i++ {
			q.Submit(funcJob{fn: func() error {
				ran.Add(1)
				return nil
			}})
		}

		if err := q.Stop(); err != nil {
			t.Fatalf("maxWorkers=%d: unexpected error: %v", maxWorkers, err)
		}
		if got := ran.Load(); got != 3 {
			t.Fatalf("maxWorkers=%d: expected 3 jobs to run, got %d", maxWorkers, got)
		}
	}
}

func TestJobQueueConcurrentJobsRunOnce(t *testing.T) {
	const numJobs = 50
	q := NewJobQueue(8)
	q.Start()

	var total atomic.Int64
	var perJob [numJobs]atomic.Int64
	var submitWG sync.WaitGroup
	submitWG.Add(numJobs)
	for i := 0; i < numJobs; i++ {
		idx := i
		go func() {
			defer submitWG.Done()
			q.Submit(funcJob{fn: func() error {
				total.Add(1)
				perJob[idx].Add(1)
				return nil
			}})
		}()
	}
	submitWG.Wait()

	if err := q.Stop(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := total.Load(); got != numJobs {
		t.Fatalf("expected %d total job executions, got %d", numJobs, got)
	}
	for i := 0; i < numJobs; i++ {
		if got := perJob[i].Load(); got != 1 {
			t.Fatalf("job %d executed %d times, want 1", i, got)
		}
	}
}

func TestJobQueueReturnsJoinedErrors(t *testing.T) {
	t.Run("no errors", func(t *testing.T) {
		q := NewJobQueue(4)
		q.Start()
		for i := 0; i < 5; i++ {
			q.Submit(funcJob{fn: func() error { return nil }})
		}
		if err := q.Stop(); err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
	})

	t.Run("multiple failures", func(t *testing.T) {
		errFirst := errors.New("first failure")
		errSecond := errors.New("second failure")
		errUnrelated := errors.New("unrelated failure")

		q := NewJobQueue(4)
		q.Start()
		q.Submit(funcJob{fn: func() error { return nil }})
		q.Submit(funcJob{fn: func() error { return errFirst }})
		q.Submit(funcJob{fn: func() error { return nil }})
		q.Submit(funcJob{fn: func() error { return errSecond }})

		err := q.Stop()
		if err == nil {
			t.Fatal("expected joined error, got nil")
		}
		if !errors.Is(err, errFirst) {
			t.Errorf("expected error to match %v, got %v", errFirst, err)
		}
		if !errors.Is(err, errSecond) {
			t.Errorf("expected error to match %v, got %v", errSecond, err)
		}
		if errors.Is(err, errUnrelated) {
			t.Errorf("did not expect error to match %v, got %v", errUnrelated, err)
		}
	})
}
