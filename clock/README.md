<!-- START doctoc generated TOC please keep comment here to allow auto update -->
<!-- DON'T EDIT THIS SECTION, INSTEAD RE-RUN doctoc TO UPDATE -->

- [Clock and Timecop](#clock-and-timecop)
  - [INSTALL](#install)
  - [FEATURES](#features)
  - [How it works](#how-it-works)
  - [USAGE](#usage)
    - [timecop.Travel](#timecoptravel)
    - [timecop.Travel + timecop.Freeze](#timecoptravel--timecopfreeze)
    - [timecop.SetSpeed](#timecopsetspeed)
    - [Testing a scheduler](#testing-a-scheduler)
  - [Freezing time](#freezing-time)
  - [Design](#design)
  - [References](#references)
  - [FAQ](#faq)
    - [What is the performance impact on my production code if I use clock?](#what-is-the-performance-impact-on-my-production-code-if-i-use-clock)
    - [Which parts of the `time` package does clock cover?](#which-parts-of-the-time-package-does-clock-cover)
    - [Why not pass a function argument or time value directly to a function/method?](#why-not-pass-a-function-argument-or-time-value-directly-to-a-functionmethod)
    - [Will this replace dependency injection for time-related configurations?](#will-this-replace-dependency-injection-for-time-related-configurations)
    - [Why not just use a global variable with `time.Now`?](#why-not-just-use-a-global-variable-with-timenow)
    - [Can I use timecop in parallel tests?](#can-i-use-timecop-in-parallel-tests)
    - [How does the clock package help with testing time-dependent goroutine synchronization?](#how-does-the-clock-package-help-with-testing-time-dependent-goroutine-synchronization)
    - [Does the `clock` package have a monotonic view of time?](#does-the-clock-package-have-a-monotonic-view-of-time)

<!-- END doctoc generated TOC please keep comment here to allow auto update -->

# Clock and Timecop

The `clock` package is designed to make testing time-dependent code more straightforward and reliable.
Acting as a drop-in replacement for the parts of the standard `time` package that read or wait on the current time,
it introduces advanced features such as "time travel", "freezing" and "time scaling",
making it easier to simulate and control time within your tests.

It’s important to note that these enhanced features are available only during testing.
In a production environment, `clock` is a direct alias to the stdlib `time` package, without any additional capabilities.
So, it’s worth noting that `clock` is intentionally designed not to allow time manipulation in production.
If your use case involves altering time in a live system, you may need to explore alternative solutions better suited to that need.

For some concurent programming related testing scenaris, it is also worth to look into using [`testing/synctest`](https://pkg.go.dev/testing/synctest).

## INSTALL

```sh
go get go.llib.dev/testcase/clock
```

## FEATURES

- Drop in replacement for the standard `time` package's `Now`, `Since`, `Sleep`, `After` and `NewTicker`
- Freeze time to a specific point.
- Travel back to a specific time, but allow time to continue moving forward.
- Scale time by a given scaling factor will cause the time to move at an accelerated pace.
- Tickers, `clock.After` and `clock.Sleep` react to time travel, so schedulers can be tested without waiting
- No dependencies other than the stdlib
- Continous and nested calls with timecop.Travel are supported
- Works with any regular Go projects

## How it works

`clock` decides once, when the package is initialised, how it behaves, based on [`testing.Testing()`](https://pkg.go.dev/testing#Testing):

- **In production**, its functions are hard-wired to the `time` package: `clock.Now` calls `time.Now`, `clock.After` calls `time.After`, and so on.
  There is no state, no lock and no API that could change this, so it can't work any other way.
- **During testing** (`go test`), its functions are wired to a single, global fake clock.
  The fake clock still uses the `time` package under the hood, so until a test manipulates it, it reports the real time.
  It keeps track of the time manipulations issued with `timecop` (travelling, freezing, speed changes),
  and notifies the pending `clock.After`, `clock.Sleep` calls and `clock.Ticker`s about them,
  so they can fire, keep waiting, or deliver the ticks that the skipped time span would have produced.

Every `timecop` call is undone as part of the test's teardown.

## USAGE

```go
package main

import (
   "go.llib.dev/testcase/assert"
   "go.llib.dev/testcase/clock"
   "go.llib.dev/testcase/clock/timecop"
   "testing"
   "time"
)

func Test(t *testing.T) {
   type Entity struct {
      CreatedAt time.Time
   }

   MyFunc := func() Entity {
      return Entity{
         CreatedAt: clock.Now(),
      }
   }

   expected := Entity{
      CreatedAt: clock.Now(),
   }

   timecop.Travel(t, expected.CreatedAt, timecop.Freeze)

   assert.Equal(t, expected, MyFunc())
}
```

Time travelling is undone as part of the test's teardown.

### timecop.Travel

`timecop.Travel` accepts either a `time.Duration`, to travel relative to the current time,
or a `time.Time`, to travel to a specific point in time.

```go
timecop.Travel(t, time.Hour)      // clock.Now() is now + 1 hour, and time keeps moving
timecop.Travel(t, -24*time.Hour)  // travelling backwards is also possible
timecop.Travel(t, time.Date(2022, 01, 01, 12, 0, 0, 0, time.Local))
```

Since `timecop.Travel` is generic, untyped constants don't work as a duration.
Use `time.Duration(0)` instead of `0`, for example, to freeze the current time: `timecop.Travel(t, time.Duration(0), timecop.Freeze)`.

### timecop.Travel + timecop.Freeze

The Freeze option stops the observed time at the point where the travel landed.
`clock.Now()` keeps returning that time until the time is unfrozen, or the test finishes.

Freezing is kept by subsequent travels, which makes stepping through time easy:

```go
timecop.Travel(t, date, timecop.Freeze)            // clock.Now() == date
timecop.Travel(t, time.Hour)                       // clock.Now() == date + 1 hour, still frozen
timecop.Travel(t, clock.Now(), timecop.Unfreeze)   // time flows again from date + 1 hour
```

### timecop.SetSpeed

Let's say you want to test a "live" integration wherein entire days could pass by
in minutes while you're able to simulate "real" activity. For example, one such use case
is being able to test reports and invoices that run in 30-day cycles in very little time while also
simulating activity via subsequent calls to your application.

```go
timecop.SetSpeed(t, 1000) // accelerate speed by 1000x times from now on. 
<-clock.After(time.Hour) // takes only 1/1000 time to finish, not an hour.
clock.Sleep(time.Hour) // same
```

### Testing a scheduler

A component that does something once a day can be tested in milliseconds.
With `timecop.DeepFreeze`, tickers only move when the test travels in time,
which gives exact control over when the scheduled work happens.

```go
func (r Reminder) Start(ctx context.Context) {
   ticker := clock.NewTicker(r.Interval)
   go func() {
      defer ticker.Stop()
      for {
         select {
         case <-ctx.Done():
            return
         case <-ticker.C:
            _ = r.Send(ctx)
         }
      }
   }()
}

func TestReminder(t *testing.T) {
   timecop.Travel(t, time.Duration(0), timecop.DeepFreeze) // tickers only move when the test travels

   var sent atomic.Int64
   ctx, cancel := context.WithCancel(context.Background())
   t.Cleanup(cancel)
   Reminder{
      Interval: 24 * time.Hour,
      Send:     func(context.Context) error { sent.Add(1); return nil },
   }.Start(ctx)

   timecop.Travel(t, 24*time.Hour-time.Second) // not a full day yet
   assert.Equal(t, sent.Load(), 0)

   timecop.Travel(t, time.Second) // the day is over
   assert.Eventually(t, time.Second, func(t testing.TB) {
      assert.Equal(t, sent.Load(), 1)
   })

   timecop.Travel(t, 3*24*time.Hour) // the ticks of the skipped days are delivered
   assert.Eventually(t, time.Second, func(t testing.TB) {
      assert.Equal(t, sent.Load(), 4)
   })
}
```

Make sure the ticker exists before travelling;
a ticker created after a time travel starts counting from the time where the travel landed.

## Freezing time

Using the `timecop` package, you can freeze time in `clock` at different levels during a time travelling.

The first level, `timecop.Freeze`, stops the timeline from moving forward but doesn't halt tickers or functions that depend on time. This is useful for testing components that depends on background goroutines that has time-based scheduling, allowing events to fire while ensuring you can assert time values in entity fields.
Think of it like freezing a river — the surface is still, but the flow underneath continues.

The second level, `timecop.DeepFreeze`, completely freezes all time-related values and prevents functions like `clock.Ticker`, `clock.After`, and `clock.Sleep` from firing until time is moved forward. This is useful for testing components with time-sensitive behaviour.
With the river example, deep freeze would mean turning a river into something like a glacier.
When time is moved forward during a deep freeze, tickers deliver the ticks that the travelled time span would have produced,
and `clock.After` / `clock.Sleep` finish if their deadline was reached.

| Timeline     | `clock.Now` / `clock.Since`  | `clock.Sleep` / `clock.After`                             | `clock.Ticker`                                       |
|--------------|------------------------------|-----------------------------------------------------------|------------------------------------------------------|
| flowing      | moves forward                | wait, or finish once a travel reaches their deadline      | ticks, and replays ticks skipped by a forward travel |
| `Freeze`     | fixed where the travel landed | still wait in real time, and finish on reaching the deadline | keeps ticking in real time                        |
| `DeepFreeze` | fixed where the travel landed | wait until a travel reaches their deadline                | halted until a forward travel, then replays ticks    |

To let time flow again, travel with the `timecop.Unfreeze` option.

## Design

The package uses a singleton pattern.
The original design had a Clock and a Timecop type to do dependency injection,
but upon doing spiking with it, it felt foreign to how we currently use time.Now() or time.After(duration).
Also, it made it possible that different components reside in different timelines,
while time should be observed as a singleton entity by the whole application.
Time manipulation seems to be a good use case where the singleton pattern is the least wrong solution.

The `time` package itself is a global, singleton upstream dependency, and components in a software rarely have different runtime clocks.
If each component received its own clock dependency, which needs faking independently,
then classicist-style tests that use many composed components would need to know
which of those components are time-sensitive, at any depth, to fake each of their clocks.
That is implementation knowledge in the tests, and very easy to slip on.
With a global clock, every component stays on the same timeline, tests can use the same constructors as production,
and time manipulation in tests becomes straightforward.

## References

The package was inspired by [travisjeffery' timecop project](https://github.com/travisjeffery/timecop).

## FAQ

### What is the performance impact on my production code if I use clock?

There is no performance impact on your production code. 
The time-travel feature is only enabled during testing. 
In a production environment, the clock's functions act as aliases for the standard `time` functions.

### Which parts of the `time` package does clock cover?

`clock` covers the functions that read or wait on the current time:
`clock.Now`, `clock.Since`, `clock.Sleep`, `clock.After` and `clock.NewTicker`.
Types, constants, parsing, formatting and time arithmetic are still used from the `time` package.

Some of the remaining functions can be expressed with `clock`:

- `time.Until(t)` → `t.Sub(clock.Now())`
- `time.Tick(d)` → `clock.NewTicker(d)`
- `time.NewTimer(d)` / `time.AfterFunc(d, f)` → `select` on `clock.After(d)`

Code that uses `time.Now` directly, such as `context.WithTimeout` or third-party libraries, is not affected by time travelling.
If a library allows configuring its time source, you can pass `clock.Now` to it.

### Why not pass a function argument or time value directly to a function/method?

While injecting time as an argument or dependency is a valid approach, the aim with `clock` was to keep the usage feeling idiomatic and close to the standard `time` package, while also making testing convenient and easy.

Using dependency injection for time related components may complicate high-level testing that involve many components.
In these cases, it's easier to simulate time changes with a shared `clock` package, rather than injecting the time component into all dependencies. This also allow your tests to use the same constructor functions as your production code and know little about which of its component is time sensitive. Also when components set fields like "CreatedAt" timestamps, it becomes very convinent to keep them in the same timeline, and make the assertions easy on the resulting entities.

### Will this replace dependency injection for time-related configurations?

For configurable values in your logic, you should still use dependency injection. However, you can efficiently test these configurations with the `clock` package by using time travel in your tests. For example, if you're designing a scheduler that takes `time.Duration` as a configuration input, you can freeze the time, set a specific duration in your test, inject it into your component, and then simulate different time scenarios based on the test cases you want to cover.

### Why not just use a global variable with `time.Now`?

That approach can work well for testing. If you consistently use that global variable throughout your project, it can be very helpful for integration tests. This is essentially how the `clock` library started. As more use cases emerged during our project, we expanded it to ensure testability for those scenarios too.

If you decide to use a global variable, I highly recommend creating a Stub function for it. This function should reset the value to `time.Now` after the test is done, ensuring clean tests cleanups. Also, be mindful of parallel testing and potential edge cases with it.

If you're looking to create a reusable component in the form of a shared package that supports time manipulation in tests, make sure the common package that has the time stub functionality is easily accessible to those using your package.

### Can I use timecop in parallel tests?

No. Time is shared by the whole test process, so a time travel in one test would affect every other test running in parallel.
To prevent this, `timecop` fails when it is used in a test that is marked with `t.Parallel()`.
When using `testcase.Spec`, mark the specs that use `timecop` with `s.HasSideEffect()`.

### How does the clock package help with testing time-dependent goroutine synchronization?

The `clock` package focuses on time manipulation rather than testing the implementation details of components using goroutines. 
It isn't designed to test time-based synchronization between goroutines, 
but rather to enable testing that focuse on the system behaviour.

For this purpose, you can use the `assert.Eventually` helper from `testcase/assert` to test systems with eventual consistency. 
This helper improves the likelihood that your goroutines will be scheduled more eagerly, 
increasing the chances that your test assertions will be met in the ideal testing time.

```go
func TestXXX(t *testing.T) {
   subject := ...

   timecop.Travel(t, time.Hour) // trigger time related behavioural change

   assert.Eventually(t, time.Second, func(t testing.TB) { // assert that eventually within a second, we expect an outcome
      got := subject.LookupSomething(...)
      assert.Equal(t, got, "expected")
   })

}
```

### Does the `clock` package have a monotonic view of time?

Monotonic time means:
- Time is always increasing steadily, without jumping backwards.
- Every thread sees time moving forward at the same rate.
- All goroutines share a single, unified notion of time.

The `clock` package inherits its time view from the standard Go time API. 
The Go standard library provides APIs to get the current time, 
which includes both the "wall clock" and the "monotonic clock".
When the system clock synchronizes and changes, the wall clock time can move backward, 
but for measurements, Go uses the monotonic time value for precise results.

The `clock` package also allows traveling backward in time. 
In this sense, `clock` isn't strictly monotonic because you can set it to a specific point in time. 
After time travel, time is monotonic again until you again make a travel back in time.

It’s open to interpretation whether the `clock` remains monotonic when time is frozen with `timecop`.
