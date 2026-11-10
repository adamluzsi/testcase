package clock_test

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.llib.dev/testcase/let"
	"go.llib.dev/testcase/pp"

	"go.llib.dev/testcase"
	"go.llib.dev/testcase/assert"
	"go.llib.dev/testcase/clock"
	"go.llib.dev/testcase/clock/internal"
	"go.llib.dev/testcase/clock/timecop"
)

const BufferTime = 50 * time.Millisecond

func ExampleNow() {
	now := clock.Now()
	_ = now
}

func TestNow(t *testing.T) {
	s := testcase.NewSpec(t)
	s.HasSideEffect()

	act := func(*testcase.T) time.Time {
		return clock.Now()
	}

	s.Test("By default, it just returns the current time", func(t *testcase.T) {
		timeNow := time.Now()
		clockNow := act(t)
		assert.Must(t).True(timeNow.Add(-1 * BufferTime).Before(clockNow))
	}, testcase.Flaky(time.Second))

	s.When("Timecop is moving in time", func(s *testcase.Spec) {
		s.Before(func(t *testcase.T) {
			timecop.Travel(t, time.Hour)
		})

		s.Then("the time  it just returns the current time", func(t *testcase.T) {
			assert.Must(t).True(time.Hour-BufferTime <= time.Until(act(t)))
		})

		s.Then("time is still moving forward", func(t *testcase.T) {
			now := act(t)

			t.Eventually(func(it *testcase.T) {
				next := act(t)
				assert.Must(it).False(now.Equal(next))
				assert.Must(it).True(next.After(now))
			})
		})

		s.And("time moved to a specific time given in non-local format", func(s *testcase.Spec) {
			expTime := let.Time(s)

			s.Before(func(t *testcase.T) {
				timecop.Travel(t, expTime.Get(t).UTC(), timecop.Freeze)
			})

			s.Then("the time it just returned in the same Local as time.Now()", func(t *testcase.T) {
				assert.Must(t).Equal(time.Now().Location(), act(t).Location())
			})

			s.Then("the time is what Travel set", func(t *testcase.T) {
				assert.Must(t).True(expTime.Get(t).Equal(act(t)))
			})
		})
	})

	s.When("Timecop is altering the flow of time", func(s *testcase.Spec) {
		s.Before(func(t *testcase.T) {
			timecop.SetSpeed(t, 2000)
		})

		s.Then("the speed of time is affected", func(t *testcase.T) {
			start := act(t)
			time.Sleep(time.Millisecond)
			after := act(t)
			duration := after.Sub(start)
			assert.Must(t).True(duration > time.Second)
		})
	})
}

func TestSleep(t *testing.T) {
	s := testcase.NewSpec(t)
	s.HasSideEffect()

	duration := testcase.Let(s, func(t *testcase.T) time.Duration {
		return time.Duration(t.Random.IntB(25, 100)) * time.Millisecond
	})
	act := func(t *testcase.T) time.Duration {
		before := time.Now()
		clock.Sleep(duration.Get(t))
		after := time.Now()
		return after.Sub(before)
	}

	s.Test("By default, it just sleeps as time.Sleep()", func(t *testcase.T) {
		assert.Must(t).True(act(t) <= duration.Get(t)+BufferTime)
	})

	s.When("Timecop change the flow of time", func(s *testcase.Spec) {
		multi := testcase.LetValue[float64](s, 1000)

		s.Before(func(t *testcase.T) {
			timecop.SetSpeed(t, multi.Get(t))
		})

		s.Then("the time it takes to sleep is affected", func(t *testcase.T) {
			expectedMaximumDuration := time.Duration(float64(duration.Get(t))/multi.Get(t)) + BufferTime
			sleptFor := act(t)
			t.Log("expectedMaximumDuration:", expectedMaximumDuration.String())
			t.Log("sleptFor:", sleptFor.String())
			assert.Must(t).True(sleptFor <= expectedMaximumDuration)
		})
	})

	s.Test("timecop travels during sleep", func(t *testcase.T) {
		duration.Set(t, time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			act(t)
			cancel()
		}()

		timecop.Travel(t, time.Second)
		select {
		case <-ctx.Done():
			t.Fatal("was not expected to finish already")
		case <-time.After(BufferTime):
			// OK
		}

		timecop.Travel(t, duration.Get(t))
		select {
		case <-ctx.Done():
			// OK
		case <-time.After(BufferTime):
			t.Fatal("was expected to finish already")
		}
	})
}

func TestAfter(t *testing.T) {
	s := testcase.NewSpec(t)
	s.HasSideEffect()

	duration := testcase.Let(s, func(t *testcase.T) time.Duration {
		return time.Duration(t.Random.IntB(24, 42)) * time.Millisecond
	})
	act := func(t *testcase.T, ctx context.Context) {
		select {
		case <-clock.After(duration.Get(t)):
		case <-ctx.Done(): // assertion already finished
		case <-t.Done(): // test already finished
		}
	}

	buftime := testcase.Let(s, func(t *testcase.T) time.Duration {
		return time.Duration(float64(duration.Get(t)) * 0.2)
	})

	s.Test("By default, it behaves as time.After()", func(t *testcase.T) {
		assert.NotWithin(t, duration.Get(t)-buftime.Get(t), func(ctx context.Context) {
			act(t, ctx)
		})
		assert.Within(t, duration.Get(t)+buftime.Get(t), func(ctx context.Context) {
			act(t, ctx)
		})
	})

	s.When("Timecop change the flow of time's speed", func(s *testcase.Spec) {
		speed := testcase.LetValue[float64](s, 2)

		s.Before(func(t *testcase.T) {
			timecop.SetSpeed(t, speed.Get(t))
		})

		alteredDuration := testcase.Let(s, func(t *testcase.T) time.Duration {
			return time.Duration(float64(duration.Get(t))/speed.Get(t)) + BufferTime
		})

		s.Then("clock.After goes faster", func(t *testcase.T) {
			assert.Within(t, alteredDuration.Get(t)+time.Millisecond, func(ctx context.Context) {
				act(t, ctx)
			})
		})
	})

	s.Test("when time travel happens during waiting on the result of clock.After, then it will affect them.", func(t *testcase.T) {
		duration := time.Hour
		ch := clock.After(duration)

		t.Log("before any travelling, just a regular check if the time is done")
		select {
		case <-ch:
			t.Fatal("it was not expected that clock.After finished already")
		default:
			// OK
		}

		t.Log("travel takes us to a time where the original duration is not yet reached")

		timecop.Travel(t, duration/2)

		select {
		case <-ch:
			t.Fatal("it was not expected that clock.After is already done since we moved less forward than the total duration")
		default:
			// OK
		}

		t.Log("travel takes us after the original duration already reached")
		timecop.Travel(t, (duration/2)+BufferTime)

		select {
		case <-ch:
			// OK
		case <-time.After(3 * time.Second):
			t.Fatal("clock.After should have finished already its work after travel that went more forward as the duration")
		}

	}) //Ω, testcase.Flaky(5*time.Second))

	s.Test("no matter what, when the wait time is zero, clock.After returns instantly", func(t *testcase.T) {
		timecop.SetSpeed(t, 0.001)
		timecop.Travel(t, time.Second, timecop.Freeze)
		assert.Within(t, time.Millisecond, func(ctx context.Context) {
			<-clock.After(0)
		}, "expected to finish instantly")
	})

	s.Test("deep freezing things before calling After will make the newly made after not moving", func(t *testcase.T) {
		timecop.Travel(t, time.Duration(0), timecop.DeepFreeze)

		var (
			duration      = time.Microsecond
			assertTimeout = time.Millisecond
			afterChannel  = clock.After(duration)
		)

		var tryReadChannel = func(ctx context.Context) {
			select {
			case <-afterChannel:
			case <-ctx.Done():
			}
		}

		assert.NotWithin(t, assertTimeout, tryReadChannel,
			"expected that channel is not readable due to deep freeze")

		timecop.Travel(t, duration/2, timecop.DeepFreeze)
		assert.NotWithin(t, assertTimeout, tryReadChannel,
			"even after travelling a shorter duration than the After(timeout)",
			"it should be still not ticking off")

		timecop.Travel(t, duration/2+time.Nanosecond, timecop.DeepFreeze)
		assert.Within(t, assertTimeout, tryReadChannel,
			"after time travel went to a time where the after should have ended already")

	})

	s.Test("when clock.After is made during deep freeze, then it delivers the current time once a time travel reaches its deadline", func(t *testcase.T) {
		timecop.Travel(t, time.Duration(0), timecop.DeepFreeze)

		duration := time.Hour
		ch := clock.After(duration)

		timecop.Travel(t, duration+time.Nanosecond)

		select {
		case got, ok := <-ch:
			assert.True(t, ok, "clock.After was expected to deliver a time value, not to close its channel without one")
			assert.False(t, got.IsZero(), "clock.After delivered a zero time")
			assert.True(t, got.Equal(clock.Now()),
				assert.MessageF("expected the frozen current time (%s), got %s", clock.Now(), got))
		case <-time.After(time.Second):
			t.Fatal("clock.After was expected to finish after travelling past its deadline")
		}
	})

	thenItsGoroutineFinishesEvenIfTheChannelIsNeverReceived := func(s *testcase.Spec) {
		s.Then("its goroutine finishes, even if the returned channel is never received", func(t *testcase.T) {
			label := t.Random.UUID()
			pprof.Do(context.Background(), pprof.Labels(goroutineLabelKey, label), func(context.Context) {
				_ = clock.After(duration.Get(t))
			})

			assert.Eventually(t, duration.Get(t)+time.Second, func(it testing.TB) {
				assert.Empty(it, labelledGoroutineStackDepths(it, label),
					"clock.After's goroutine was expected to finish")
			})
		})
	}

	thenItsGoroutineFinishesEvenIfTheChannelIsNeverReceived(s)

	thenItDeliversASingleValueAndNeverClosesTheChannel := func(s *testcase.Spec) {
		s.Then("like time.After, it delivers a single value, and never closes the channel", func(t *testcase.T) {
			ch := clock.After(duration.Get(t))

			select {
			case got, ok := <-ch:
				assert.True(t, ok, "the first receive was expected to get a value")
				assert.False(t, got.IsZero(), "clock.After delivered a zero time")
			case <-time.After(duration.Get(t) + time.Second):
				t.Fatal("clock.After was expected to deliver a value once its duration passed")
			}

			assert.NotWithin(t, BufferTime, func(ctx context.Context) {
				select {
				case <-ch:
				case <-ctx.Done():
				}
			}, "a second receive was expected to block, as with time.After, whose channel is never closed")
		})
	}

	thenItDeliversASingleValueAndNeverClosesTheChannel(s)

	s.When("the duration is zero", func(s *testcase.Spec) {
		duration.LetValue(s, 0)

		thenItsGoroutineFinishesEvenIfTheChannelIsNeverReceived(s)
		thenItDeliversASingleValueAndNeverClosesTheChannel(s)
	})
}

func Test_testTimeWithMinusDuration(t *testing.T) {
	select {
	case <-time.After(-42):
		// OK
	case <-time.After(time.Second):
		t.Fatal("time after was not expected to spend too much time on a minus value")
	}
}

func Test_race(t *testing.T) {
	write := func() {
		timecop.Travel(t, time.Millisecond)
		timecop.SetSpeed(t, 1)
	}
	read := func() {
		clock.Now()
		clock.Sleep(time.Millisecond)
		clock.After(time.Millisecond)
	}
	testcase.Race(write, read, read, read, read)
}

func TestNewTicker(t *testing.T) {
	const failureRateMultiplier float64 = 0.70
	var adjust = func(n int64) int64 {
		return int64(float64(n) * failureRateMultiplier)
	}
	s := testcase.NewSpec(t, testcase.Flaky(2))

	duration := testcase.Let[time.Duration](s, nil)
	ticker := testcase.Let(s, func(t *testcase.T) *clock.Ticker {
		ticker := clock.NewTicker(duration.Get(t))
		t.Defer(ticker.Stop)
		return ticker
	})

	s.Test("by default, clock.Ticker behaves as time.Ticker", func(t *testcase.T) {
		duration.Set(t, time.Second/1000)

		var (
			clockTicks, timeTicks int64
			wg                    sync.WaitGroup
			done                  = make(chan struct{})
		)

		var (
			dur         = duration.Get(t)
			clockTicker = clock.NewTicker(dur)
			timeTicker  = time.NewTicker(dur)
		)
		t.Defer(clockTicker.Stop)
		t.Defer(timeTicker.Stop)

		wg.Add(2)
		go testcase.Race(
			func() {
				defer wg.Done()
				for {
					select {
					case <-done:
						return
					case <-clockTicker.C:
						atomic.AddInt64(&clockTicks, 1)
					}
				}
			},
			func() {
				defer wg.Done()
				for {
					select {
					case <-done:
						return
					case <-timeTicker.C:
						atomic.AddInt64(&timeTicks, 1)
					}
				}
			},
		)

		time.Sleep(time.Second / 10)
		close(done)
		wg.Wait()

		assert.True(t, 10 < timeTicks)
		assert.True(t, adjust(100/10) <= timeTicks)
		assert.True(t, adjust(100/10) <= clockTicks)
	})

	s.Test("time travelling affect ticks", func(t *testcase.T) {
		duration.Set(t, time.Duration(t.Random.IntBetween(int(time.Minute), int(time.Hour))))
		ticker := ticker.Get(t) // the ticker is made before the time travels
		var (
			now  int64
			done = make(chan struct{})
		)
		defer close(done)
		go func() {
			select {
			case at := <-ticker.C:
				t.Log("ticker ticked", pp.Format(at))
				atomic.AddInt64(&now, at.Unix())
			case <-done:
				return
			}
		}()

		t.Log("normal scenario, no tick yet expected")
		time.Sleep(time.Millisecond)
		runtime.Gosched()
		assert.Empty(t, atomic.LoadInt64(&now), "no tick expected yet")

		t.Log("time travel to the future, but before the tick is suppose to happen")
		timecop.Travel(t, duration.Get(t)/2) // travel to a time in the future where the ticker is still not fired
		runtime.Gosched()
		assert.Empty(t, atomic.LoadInt64(&now), "tick is still not expected")

		t.Log("time travel after the ")
		beforeTravel := clock.Now()
		timecop.Travel(t, (duration.Get(t)/2)+time.Nanosecond) // travel to a time, where the ticker should fire
		runtime.Gosched()

		assert.Eventually(t, time.Second, func(t testing.TB) {
			got := atomic.LoadInt64(&now)
			assert.NotEmpty(t, got)
			assert.True(t, beforeTravel.Unix() <= got, "tick is expected at this point")
		})
	})

	s.Test("freezing will not affect the frequency of the ticks only the returned time, as ticks often used for background scheduling", func(t *testcase.T) {
		timecop.Travel(t, time.Now(), timecop.Freeze)
		duration.Set(t, time.Second/10)

		var ticks int64
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-t.Done():
					return
				}
			}
		}()

		time.Sleep(duration.Get(t) * 2)
		assert.True(t, 0 < atomic.LoadInt64(&ticks))

		const additionalTicks = 10000
		timecop.Travel(t, duration.Get(t)*additionalTicks)

		// this test is very histerical,
		// and refuses to have the other goroutine get proper scheduling,
		// so here we are, scheduling it ourselves
		// and have a very long deadline for assert.Eventually.
		assert.Eventually(t, 1000*duration.Get(t), func(t testing.TB) {
			runtime.Gosched()
			time.Sleep(time.Nanosecond)

			currentTicks := atomic.LoadInt64(&ticks)
			expMinTicks := int64(additionalTicks * failureRateMultiplier)
			t.Log("additional ticks:", additionalTicks)
			t.Log("current ticks:", currentTicks)
			t.Log("min exp ticks:", expMinTicks)
			assert.True(t, expMinTicks < currentTicks)
		})
	})

	s.Test("deep freeze that happened before the creation of ticker will make them halted from the get go", func(t *testcase.T) {
		timecop.Travel(t, time.Duration(0), timecop.DeepFreeze)
		duration.Set(t, time.Microsecond)

		var (
			ticks int64
			done  = make(chan struct{})
		)
		defer close(done)
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-done:
					return
				}
			}
		}()

		time.Sleep(time.Second / 10)
		assert.Equal(t, atomic.LoadInt64(&ticks), 0)
	})

	s.Test("deep freeze that happened during the ticker's lifetime will affect the frequency of the ticks as it will make it halt", func(t *testcase.T) {
		duration.Set(t, time.Second)
		ticker := ticker.Get(t) // the ticker is made before the deep freeze and the travel
		timecop.Travel(t, time.Duration(0), timecop.DeepFreeze)
		_, ok := internal.Check()
		assert.True(t, ok)

		var ticks int64
		go func() {
			for {
				select {
				case <-ticker.C:
					atomic.AddInt64(&ticks, 1)
				case <-t.Done():
					return
				}
			}
		}()

		// time.Sleep(time.Second)
		// travel 3 tick ahead
		timecop.Travel(t, 3*duration.Get(t)+time.Nanosecond, timecop.DeepFreeze)

		time.Sleep(3 * time.Second)

		assert.Eventually(t, time.Second, func(t testing.TB) {
			assert.Equal(t, atomic.LoadInt64(&ticks), 3)
		})
	})

	s.TODO("travelling backwards will make the ticks freeze in time until the last ticked at is reached")

	s.Test("time travelling doesn't grow the stack of the ticker's goroutine", func(t *testcase.T) {
		duration.Set(t, time.Hour)
		label := t.Random.UUID()
		pprof.Do(context.Background(), pprof.Labels(goroutineLabelKey, label), func(context.Context) {
			ticker.Get(t)
		})

		t.Log("a tick after a time travel proves that the ticker's goroutine is up and handling time travels")
		timecop.Travel(t, duration.Get(t)+time.Nanosecond)
		select {
		case <-ticker.Get(t).C:
		case <-time.After(time.Second):
			t.Fatal("the ticker was expected to tick after travelling past its duration")
		}
		before := maxLabelledGoroutineStackDepth(t, label)

		for i := 0; i < 20; i++ {
			timecop.Travel(t, time.Second)
			time.Sleep(time.Millisecond)
		}

		assert.Eventually(t, time.Second, func(it testing.TB) {
			after := maxLabelledGoroutineStackDepth(it, label)
			assert.True(it, after <= before,
				assert.Message(fmt.Sprintf("stack depth before: %d, after: %d", before, after)))
		})
	})

	s.Test("travelling forward with deep freeze flag will cause the ticker to tick the amount it should have if the time was spent", func(t *testcase.T) {
		duration.Set(t, time.Microsecond)

		var (
			ticks int64
			done  = make(chan struct{})
		)
		defer close(done)
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-done:
					return
				}
			}
		}()

		time.Sleep(time.Second / 20)

		timecop.Travel(t, time.Duration(0), timecop.DeepFreeze)
		time.Sleep(2 * duration.Get(t))

		var ticksAfterFreezing int64
		assert.Eventually(t, time.Second, func(t testing.TB) {
			curTicks := atomic.LoadInt64(&ticks)
			if ticksAfterFreezing == curTicks {
				return
			}
			ticksAfterFreezing = curTicks
			runtime.Gosched()
			time.Sleep(time.Nanosecond)
		})

		time.Sleep(time.Second / 20)
		assert.True(t, int64(float64(ticksAfterFreezing)*failureRateMultiplier) <= atomic.LoadInt64(&ticks))
	})

	s.Test("ticks are continous", func(t *testcase.T) {
		duration.Set(t, time.Second/100)

		var (
			ticks int64
			done  = make(chan struct{})
		)
		defer close(done)
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-done:
					return
				}
			}
		}()

		time.Sleep(time.Second / 10)
		assert.True(t, adjust(100/10) <= atomic.LoadInt64(&ticks))
	})

	s.Test("duration is scaled", func(t *testcase.T) {
		timecop.SetSpeed(t, 100) // 100x times faster
		duration.Set(t, time.Second)

		var (
			ticks int64
			done  = make(chan struct{})
		)
		defer close(done)
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-done:
					return
				}
			}
		}()

		time.Sleep(time.Second / 10)
		assert.True(t, adjust(100/10) <= atomic.LoadInt64(&ticks))
	})

	s.Test("duration is scaled midflight", func(t *testcase.T) {
		duration.Set(t, time.Second/100)

		var (
			ticks int64
			done  = make(chan struct{})
		)
		defer close(done)
		go func() {
			for {
				select {
				case <-ticker.Get(t).C:
					atomic.AddInt64(&ticks, 1)
				case <-done:
					return
				}
			}
		}()

		t.Log("ticks:", atomic.LoadInt64(&ticks))
		time.Sleep(time.Second/10 + time.Microsecond)
		runtime.Gosched()
		var expectedTickCount int64 = adjust(100 / 10)
		t.Log("exp:", expectedTickCount, "got:", atomic.LoadInt64(&ticks))
		assert.True(t, expectedTickCount <= atomic.LoadInt64(&ticks))

		timecop.SetSpeed(t, 1000) // 100x times faster
		time.Sleep(time.Second/10 + time.Microsecond)
		runtime.Gosched()
		expectedTickCount += adjust(100 / 10 * 1000)
		t.Log("exp:", expectedTickCount, "got:", atomic.LoadInt64(&ticks))
		assert.True(t, expectedTickCount <= atomic.LoadInt64(&ticks))
		// *FLAKY
	})

	s.Test("stopping an already stopped ticker has no effect, as with time.Ticker", func(t *testcase.T) {
		// The ticker is not stopped as part of the teardown,
		// so a Stop that never returns fails this test, without blocking the teardown as well.
		ticker := clock.NewTicker(time.Hour)
		ticker.Stop()

		assert.Within(t, time.Second, func(ctx context.Context) {
			ticker.Stop()
		}, "the second Stop was expected to return")
	})

	t.Run("race", func(t *testing.T) {
		ticker := clock.NewTicker(time.Nanosecond)
		const timeout = 50 * time.Millisecond

		testcase.Race(
			func() {
				select {
				case <-ticker.C:
				case <-clock.After(timeout):
				}
			},
			func() {
				ticker.Reset(time.Minute)
			},
			func() {
				<-clock.After(timeout)
				ticker.Stop()
			},
		)
	})
}

func TestSince(t *testing.T) {
	s := testcase.NewSpec(t)

	var (
		start = let.Var[time.Time](s, nil)
	)
	act := let.Act(func(t *testcase.T) time.Duration {
		return clock.Since(start.Get(t))
	})

	s.Test("duration returned", func(t *testcase.T) {
		wait := t.Random.DurationBetween(time.Millisecond, 250*time.Millisecond)
		start.Set(t, time.Now())
		time.Sleep(wait)
		got := act(t)
		assert.True(t, wait <= got)
	})

	s.When("timecop mocked Now() + Since where start time happened in the past", func(s *testcase.Spec) {
		var (
			now = let.Var(s, func(t *testcase.T) time.Time {
				n := t.Random.Time()
				timecop.Travel(t, n, timecop.Freeze)
				return n
			})
			duration = let.DurationBetween(s, time.Second, time.Hour)
		)

		s.And("start time happened in the past", func(s *testcase.Spec) {
			start.Let(s, func(t *testcase.T) time.Time {
				return now.Get(t).Add(duration.Get(t) * -1)
			})

			s.Then("the duration is returned back", func(t *testcase.T) {
				assert.Equal(t, duration.Get(t), act(t))
			})
		})

		s.And("start time happened in the future", func(s *testcase.Spec) {
			start.Let(s, func(t *testcase.T) time.Time {
				return now.Get(t).Add(duration.Get(t) * +1)
			})

			s.Then("duration is negative", func(t *testcase.T) {
				assert.True(t, act(t) < 0)
			})

			s.Then("duration is returned", func(t *testcase.T) {
				assert.Equal(t, duration.Get(t), -1*act(t))
			})
		})
	})

	s.Test("parity with time.Since", func(t *testcase.T) {
		// past
		wait := t.Random.DurationBetween(time.Millisecond, 250*time.Millisecond)
		past := time.Now()
		time.Sleep(wait)
		got1 := clock.Since(past)
		got2 := time.Since(past)
		assert.True(t, wait <= got1)
		assert.True(t, wait <= got2)
		// future
		future := time.Now().Add(time.Hour)
		got1 = clock.Since(future)
		got2 = time.Since(future)
		assert.True(t, got1 < 0)
		assert.True(t, got2 < 0)
	})
}

func TestNewTicker_withZeroDuration(t *testing.T) {
	t.Log("time.NewTicker with zero behaves as ")
	assert.Panic(t, func() {
		time.NewTicker(0)
	})

	t.Log("clock.NewTicker with zero behaves as ")
	assert.Panic(t, func() {
		clock.NewTicker(0)
	})
}

// TestNewTicker_timeTravelAroundCreation covers time travels that happen before or while a ticker is made.
//
// Unlike TestNewTicker, it doesn't use testcase.Flaky,
// because a retry would hide a tick that was delivered more than once.
func TestNewTicker_timeTravelAroundCreation(t *testing.T) {
	s := testcase.NewSpec(t)
	s.HasSideEffect()

	duration := testcase.LetValue(s, time.Hour)
	travelOptions := testcase.Let(s, func(t *testcase.T) []timecop.TravelOption {
		return nil
	})

	// countTicks counts the ticks of the ticker until the test is done.
	countTicks := func(t *testcase.T, ticker *clock.Ticker) *int64 {
		var ticks int64
		go func() {
			for {
				select {
				case <-ticker.C:
					atomic.AddInt64(&ticks, 1)
				case <-t.Done():
					return
				}
			}
		}()
		return &ticks
	}

	newCountedTicker := func(t *testcase.T) *int64 {
		ticker := clock.NewTicker(duration.Get(t))
		t.Defer(ticker.Stop)
		return countTicks(t, ticker)
	}

	thenTheTickerCountsItsTicksFromItsCreation := func(s *testcase.Spec) {
		s.Then("the new ticker doesn't replay the earlier time travel as ticks", func(t *testcase.T) {
			ticks := newCountedTicker(t)

			time.Sleep(BufferTime)
			assert.Equal(t, atomic.LoadInt64(ticks), 0,
				"a ticker was not expected to tick before its duration passed since its creation")
		})

		s.Then("the new ticker ticks once, when a time travel passes its duration since its creation", func(t *testcase.T) {
			ticks := newCountedTicker(t)

			timecop.Travel(t, duration.Get(t)+time.Nanosecond)

			assert.Eventually(t, time.Second, func(it testing.TB) {
				assert.True(it, 1 <= atomic.LoadInt64(ticks), "a tick was expected after the travel")
			})
			time.Sleep(BufferTime)
			assert.Equal(t, atomic.LoadInt64(ticks), 1,
				"the travel passed a single tick's duration, so exactly one tick was expected")
		})
	}

	s.When("a time travel happened before the ticker was made", func(s *testcase.Spec) {
		s.Before(func(t *testcase.T) {
			timecop.Travel(t, 10*duration.Get(t), travelOptions.Get(t)...)
		})

		thenTheTickerCountsItsTicksFromItsCreation(s)

		s.And("the time travel deep froze the time", func(s *testcase.Spec) {
			travelOptions.Let(s, func(t *testcase.T) []timecop.TravelOption {
				return []timecop.TravelOption{timecop.DeepFreeze}
			})

			thenTheTickerCountsItsTicksFromItsCreation(s)
		})
	})

	s.Test("when many tickers are made right before a time travel, then each of them ticks for the travel only once", func(t *testcase.T) {
		// A travel is only at risk of being handled twice when it lands while a ticker is still starting up,
		// so each round makes a burst of tickers right before travelling.
		// The travel goes one and a half ticks forward, which is still exactly one tick,
		// but leaves enough room that a duplicated handling of the travel would replay a second tick.
		const rounds, tickerCount = 5, 1000
		for round := 0; round < rounds; round++ {
			// a zero travel ensures that the round's tickers aren't made right after the previous round's travel
			timecop.Travel(t, time.Duration(0))

			var (
				d        = duration.Get(t)
				tickers  = make([]*clock.Ticker, 0, tickerCount)
				counters = make([]*int64, 0, tickerCount)
			)
			for i := 0; i < tickerCount; i++ {
				ticker := clock.NewTicker(d)
				tickers = append(tickers, ticker)
				counters = append(counters, countTicks(t, ticker))
			}
			t.Defer(func() {
				for _, ticker := range tickers {
					ticker.Stop()
				}
			})

			timecop.Travel(t, d+d/2)

			assert.Eventually(t, 3*time.Second, func(it testing.TB) {
				for _, ticks := range counters {
					assert.True(it, 1 <= atomic.LoadInt64(ticks), "every ticker was expected to tick after the travel")
				}
			})
			time.Sleep(BufferTime)
			unexpected := map[int]int64{} // ticker index -> tick count
			for i, ticks := range counters {
				if n := atomic.LoadInt64(ticks); n != 1 {
					unexpected[i] = n
				}
			}
			assert.Empty(t, unexpected, assert.MessageF("round %d: the travel passed a single tick's duration, "+
				"so every ticker was expected to tick exactly once", round))
		}
	})
}

const goroutineLabelKey = "clock_test"

// labelledGoroutineStackDepths returns the stack depth of every goroutine
// that carries the goroutineLabelKey pprof label with the given value.
// Goroutines inherit the labels of the goroutine that started them,
// so the goroutines that a call starts within pprof.Do can be tracked down this way.
func labelledGoroutineStackDepths(tb testing.TB, value string) []int {
	tb.Helper()
	var buf bytes.Buffer
	assert.Must(tb).NoError(pprof.Lookup("goroutine").WriteTo(&buf, 1))
	label := fmt.Sprintf("%q:%q", goroutineLabelKey, value)
	var depths []int
	// With debug=1, goroutines that share the same stack and labels are grouped into one record.
	// A record starts with an "N @ 0x... 0x..." header line, where N is the number of goroutines,
	// then comes the "# labels: {...}" line, followed by one "#\t" prefixed line per stack frame.
	for _, record := range strings.Split(buf.String(), "\n\n") {
		var (
			count, depth int
			labelled     bool
		)
		for _, line := range strings.Split(record, "\n") {
			switch {
			case strings.HasPrefix(line, "# labels: "):
				labelled = strings.Contains(line, label)
			case strings.HasPrefix(line, "#\t"):
				depth++
			default:
				_, _ = fmt.Sscanf(line, "%d @", &count)
			}
		}
		if !labelled {
			continue
		}
		for i := 0; i < count; i++ {
			depths = append(depths, depth)
		}
	}
	return depths
}

func maxLabelledGoroutineStackDepth(tb testing.TB, value string) int {
	tb.Helper()
	depths := labelledGoroutineStackDepths(tb, value)
	assert.Must(tb).NotEmpty(depths, "no goroutine was found with the label")
	var deepest int
	for _, depth := range depths {
		if deepest < depth {
			deepest = depth
		}
	}
	return deepest
}
