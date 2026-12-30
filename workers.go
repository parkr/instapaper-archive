package main

// This modified text is an extract of the original Stack Overflow Documentation
// created by following contributors and released under CC BY-SA 3.0
// This website is not affiliated with Stack Overflow
// https://riptutorial.com/go/example/18325/job-queue-with-worker-pool

import (
	"errors"
	"sync"
)

// Job - interface for job processing
type Job interface {
	Process() error
}

// Worker - the worker threads that actually process the jobs
type Worker struct {
	done             *sync.WaitGroup
	readyPool        chan chan Job
	assignedJobQueue chan Job
	onError          func(error)

	quit chan bool
}

// JobQueue - a queue for enqueueing jobs to be processed
type JobQueue struct {
	internalQueue     chan Job
	readyPool         chan chan Job
	workers           []*Worker
	dispatcherStopped *sync.WaitGroup
	workersStopped    *sync.WaitGroup
	quit              chan bool

	errsMu sync.Mutex
	errs   []error
}

// NewJobQueue - creates a new job queue
func NewJobQueue(maxWorkers int) *JobQueue {
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	workersStopped := sync.WaitGroup{}
	readyPool := make(chan chan Job, maxWorkers)
	workers := make([]*Worker, maxWorkers)
	q := &JobQueue{
		internalQueue:     make(chan Job),
		readyPool:         readyPool,
		workers:           workers,
		dispatcherStopped: &sync.WaitGroup{},
		workersStopped:    &workersStopped,
		quit:              make(chan bool),
	}
	for i := 0; i < maxWorkers; i++ {
		w := NewWorker(readyPool, &workersStopped)
		w.onError = q.recordErr
		workers[i] = w
	}
	return q
}

func (q *JobQueue) recordErr(err error) {
	if err == nil {
		return
	}
	q.errsMu.Lock()
	q.errs = append(q.errs, err)
	q.errsMu.Unlock()
}

// Start - starts the worker routines and dispatcher routine
func (q *JobQueue) Start() {
	for i := 0; i < len(q.workers); i++ {
		q.workers[i].Start()
	}
	q.dispatcherStopped.Add(1)
	go q.dispatch()
}

// Stop - stops the workers and dispatcher routine and returns any job errors
func (q *JobQueue) Stop() error {
	q.quit <- true
	q.dispatcherStopped.Wait()
	q.errsMu.Lock()
	defer q.errsMu.Unlock()
	return errors.Join(q.errs...)
}

func (q *JobQueue) dispatch() {
	for {
		select {
		case job := <-q.internalQueue: // We got something in on our queue
			workerChannel := <-q.readyPool // Check out an available worker
			workerChannel <- job           // Send the request to the channel
		case <-q.quit:
			for i := 0; i < len(q.workers); i++ {
				q.workers[i].Stop()
			}
			q.workersStopped.Wait()
			q.dispatcherStopped.Done()
			return
		}
	}
}

// Submit - adds a new job to be processed
func (q *JobQueue) Submit(job Job) {
	q.internalQueue <- job
}

// NewWorker - creates a new worker
func NewWorker(readyPool chan chan Job, done *sync.WaitGroup) *Worker {
	return &Worker{
		done:             done,
		readyPool:        readyPool,
		assignedJobQueue: make(chan Job),
		quit:             make(chan bool),
	}
}

// Start - begins the job processing loop for the worker
func (w *Worker) Start() {
	w.done.Add(1)
	go func() {
		for {
			w.readyPool <- w.assignedJobQueue // check the job queue in
			select {
			case job := <-w.assignedJobQueue: // see if anything has been assigned to the queue
				if err := job.Process(); err != nil && w.onError != nil {
					w.onError(err)
				}
			case <-w.quit:
				w.done.Done()
				return
			}
		}
	}()
}

// Stop - stops the worker
func (w *Worker) Stop() {
	w.quit <- true
}
