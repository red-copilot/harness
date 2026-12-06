package contract

import (
	"context"
	"errors"
	"sync"
)

// HandlerFunc implements a deterministic mock worker response.
type HandlerFunc func(context.Context, Task) (Result, error)

// Mock is a concurrency-safe Worker for dispatcher and worker-contract tests.
type Mock struct {
	mu      sync.Mutex
	handler HandlerFunc
	tasks   []Task
}

// NewMock returns a mock worker using handler. A nil handler causes Execute to
// fail closed.
func NewMock(handler HandlerFunc) *Mock {
	return &Mock{handler: handler}
}

// Execute records the task and delegates to the configured handler.
func (m *Mock) Execute(ctx context.Context, task Task) (Result, error) {
	if m == nil {
		return Result{}, errors.New("mock worker is nil")
	}
	m.mu.Lock()
	handler := m.handler
	m.tasks = append(m.tasks, cloneTask(task))
	m.mu.Unlock()
	if handler == nil {
		return Result{}, errors.New("mock worker handler is nil")
	}
	return handler(ctx, task)
}

// Tasks returns a copy of all observed tasks in invocation order.
func (m *Mock) Tasks() []Task {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tasks := make([]Task, len(m.tasks))
	for i, task := range m.tasks {
		tasks[i] = cloneTask(task)
	}
	return tasks
}

func cloneTask(task Task) Task {
	task.Payload = append([]byte(nil), task.Payload...)
	return task
}

var _ Worker = (*Mock)(nil)
