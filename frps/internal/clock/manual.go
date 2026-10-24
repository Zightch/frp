package clock

import (
	"context"
	"sort"
	"sync"
	"time"
)

type Manual struct {
	mu     sync.Mutex
	cond   *sync.Cond
	now    time.Time
	active int
	nextID int
	jobs   map[int]*manualJob
}

type manualJob struct {
	id         int
	name       string
	ctx        context.Context
	interval   time.Duration
	intervalFn func() time.Duration
	next       time.Time
	fn         func(context.Context, time.Time)
	task       *task
}

func NewManual(start time.Time) *Manual {
	manual := &Manual{
		now:  start.UTC(),
		jobs: make(map[int]*manualJob),
	}
	manual.cond = sync.NewCond(&manual.mu)
	return manual
}

func (m *Manual) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

func (m *Manual) Go(ctx context.Context, _ string, fn func(context.Context)) Task {
	task := newTask()

	m.mu.Lock()
	m.active++
	m.mu.Unlock()

	go func() {
		defer close(task.done)
		defer m.finishWork()
		fn(ctx)
	}()

	return task
}

func (m *Manual) Every(ctx context.Context, name string, interval time.Duration, fn func(context.Context, time.Time)) Task {
	if interval <= 0 {
		panic("manual scheduler interval must be positive")
	}
	return m.every(ctx, name, interval, nil, fn)
}

func (m *Manual) EveryDynamic(ctx context.Context, name string, interval func() time.Duration, fn func(context.Context, time.Time)) Task {
	if interval == nil {
		panic("manual scheduler interval function is required")
	}
	return m.every(ctx, name, 0, interval, fn)
}

func (m *Manual) every(ctx context.Context, name string, interval time.Duration, intervalFn func() time.Duration, fn func(context.Context, time.Time)) Task {
	task := newTask()

	m.mu.Lock()
	m.nextID++
	jobID := m.nextID
	job := &manualJob{
		id:         jobID,
		name:       name,
		ctx:        ctx,
		interval:   interval,
		intervalFn: intervalFn,
		fn:         fn,
		task:       task,
	}
	job.next = m.now.Add(job.currentInterval())
	m.jobs[jobID] = job
	m.mu.Unlock()

	go func() {
		<-ctx.Done()
		m.mu.Lock()
		delete(m.jobs, jobID)
		m.mu.Unlock()
		close(task.done)
	}()

	return task
}

func (j *manualJob) currentInterval() time.Duration {
	if j.intervalFn != nil {
		if interval := j.intervalFn(); interval > 0 {
			return interval
		}
	}
	if j.interval > 0 {
		return j.interval
	}
	return time.Second
}

func (m *Manual) Advance(d time.Duration) {
	if d < 0 {
		panic("manual clock cannot move backwards")
	}

	m.mu.Lock()
	m.now = m.now.Add(d)

	for {
		job := m.nextDueJobLocked()
		if job == nil {
			m.mu.Unlock()
			return
		}

		firedAt := job.next
		job.next = m.now.Add(job.currentInterval())
		m.active++
		m.mu.Unlock()

		job.fn(job.ctx, firedAt)

		m.finishWork()
		m.mu.Lock()
	}
}

func (m *Manual) WaitIdle() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for m.active > 0 {
		m.cond.Wait()
	}
}

func (m *Manual) PendingJobNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	names := make([]string, 0, len(m.jobs))
	for _, job := range m.jobs {
		names = append(names, job.name)
	}
	sort.Strings(names)
	return names
}

func (m *Manual) finishWork() {
	m.mu.Lock()
	m.active--
	m.cond.Broadcast()
	m.mu.Unlock()
}

func (m *Manual) nextDueJobLocked() *manualJob {
	var due *manualJob
	for _, job := range m.jobs {
		if job.ctx.Err() != nil {
			continue
		}
		if job.next.After(m.now) {
			continue
		}
		if due == nil || job.next.Before(due.next) || (job.next.Equal(due.next) && job.id < due.id) {
			due = job
		}
	}
	return due
}
