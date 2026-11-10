package internal

import (
	"sync"
	"time"
)

// handler is a registered time travel event subscriber.
type handler struct {
	channel chan<- TimeTravelEvent
	// done is closed when the handler is unregistered.
	// It releases publish goroutines still blocked on the send,
	// after the receiver goroutine has already exited.
	done chan struct{}
}

var handlers = make(map[int]handler)

type TimeTravelEvent struct {
	Deep   bool
	Freeze bool
	When   time.Time
	Prev   time.Time
}

// Notify registers c to receive the time travel events that happen after the registration.
// The returned function unregisters c.
func Notify(c chan<- TimeTravelEvent) func() {
	defer mSync()()
	return subscribe(c)
}

// Subscribe registers c to receive the time travel events, just like Notify does.
// It also returns the time travel state and the current time as they were at the moment of the registration.
// Every time travel is either already part of the returned state, or delivered to c as an event, but never both.
func Subscribe(c chan<- TimeTravelEvent) (_ TimeTravelEvent, now time.Time, unsubscribe func()) {
	defer mSync()()
	tt, _ := lookupTimeTravelEvent()
	return tt, getTime().Local(), subscribe(c)
}

// subscribe expects the caller to hold the write lock.
func subscribe(c chan<- TimeTravelEvent) func() {
	if c == nil {
		panic("clock: Notify using nil channel")
	}
	var index int
	for i := 0; true; i++ {
		if _, ok := handlers[i]; !ok {
			index = i
			break
		}
	}
	h := handler{channel: c, done: make(chan struct{})}
	handlers[index] = h
	var once sync.Once
	return func() {
		defer mSync()()
		delete(handlers, index)
		// release any publish goroutine still waiting to deliver to c.
		once.Do(func() { close(h.done) })
	}
}

func Check() (TimeTravelEvent, bool) {
	defer mRSync()()
	return lookupTimeTravelEvent()
}

func lookupTimeTravelEvent() (TimeTravelEvent, bool) {
	return TimeTravelEvent{
		Deep:   chrono.Timeline.Deep,
		Freeze: chrono.Timeline.Frozen,
		When:   chrono.Timeline.When,
		Prev:   chrono.Timeline.Prev,
	}, !chrono.Timeline.IsZero()
}

// notify publishes the current time travel state to the registered handlers.
// It expects the caller to hold the write lock of the time travel that it publishes,
// so no handler can register between the travel and the publishing,
// and no other travel can change the state that is published.
func notify() {
	tt, _ := lookupTimeTravelEvent()
	var publish = func(h handler) {
		defer recover()
		select {
		case h.channel <- tt:
		case <-h.done:
		}
	}
	for _, h := range handlers {
		go publish(h)
	}
}
