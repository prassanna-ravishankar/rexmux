package spool

import (
	"context"

	"github.com/fsnotify/fsnotify"
)

// Watch signals on the returned channel whenever block's new/ or waiting/
// changes. It uses the kernel's file notifications (kqueue, inotify), not
// polling. Signals coalesce: a receiver rescans the box on each one. The
// channel closes when ctx ends or the watcher fails.
func (s Spool) Watch(ctx context.Context, block string) (<-chan struct{}, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"new", "waiting"} {
		if err := w.Add(s.dir(block, sub)); err != nil {
			w.Close()
			return nil, err
		}
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		defer w.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-w.Events:
				if !ok {
					return
				}
				select {
				case out <- struct{}{}:
				default:
				}
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return out, nil
}
