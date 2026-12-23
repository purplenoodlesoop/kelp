# Programs with state and events

A server, a daemon, a bot or anything else that runs for long and reacts has
three parts:

- **The core is a pure function**, `(Array<Action>, S) step(S state, Instant
  now, Event event)`. An event is anything the program is told: a request, a
  message, time passing. An action is anything it is to do about it. Every rule
  is in here, time is an argument, and nothing waits.
- **One task owns the state.** It receives an event, runs `step`, performs the
  actions in order, and goes on with the new state. Since nobody else has the
  state, there are no locks, no retries and no "changed" flags.
- **Effects are at the edge.** Actions are performed through small effects of
  your own. Sources are tasks that only send events. Work that takes long (a
  call to another machine) runs in a task of its own and sends its result back as
  an event, so the owner never waits for it.

So tests feed events and compare actions, without a clock, a network or a task.
A program that does one thing and ends needs none of this: pure functions, a few
effects and `main`.

## The core

```kelp beats/Heartbeats.kelp
/// Which devices are alive. A device sends heartbeats, and one that has sent none for `patience` is
/// silent.

import Std.Map (Map)
import Std.Time (Duration, Instant)

type Device(String)

/// What the program is told.
type Event =
  | Beat(Device)
  /// Time has passed.
  | Tick

/// What the program is to do.
type Action = AnnounceAlive(Device) | AnnounceSilent(Device)

/// Every device heard of.
opaque type Devices(Map<Device, _Life> all)

type _Life = Alive(Instant lastBeat) | Silent

Duration patience = Time.minutes(3)

/// Announces each change once.
(Array<Action>, Devices) step(Devices devices, Instant now, Event event) {
  match event {
    Beat(device) -> _beat(devices, now, device),
    Tick -> _tick(devices, now)
  }
}

(Array<Action>, Devices) _beat(Devices devices, Instant now, Device device) {
  actions = match Map.get(devices.all, device) {
    Some(Alive(...)) -> [],
    Some(Silent) | None -> [AnnounceAlive(device)]
  }
  (actions, Devices(all = Map.insert(devices.all, device, Alive(lastBeat = now))))
}

(Array<Action>, Devices) _tick(Devices devices, Instant now) {
  overdue = Map.filter(devices.all, (_, life) -> _isOverdue(life, now))
  silenced = Functor.map(overdue, (_) -> Silent)
  (Functor.map(Map.keys(overdue), AnnounceSilent), Devices(all = devices.all ++ silenced))
}

Bool _isOverdue(_Life life, Instant now) {
  match life {
    Alive(lastBeat) -> Time.add(lastBeat, patience) <= now,
    Silent -> False
  }
}

instance Empty<Devices> {
  empty() { Devices(all = Empty.empty()) }
}
```

## Its tests

A story of events, and what is done about each:

```kelp beats/HeartbeatsTests.kelp
import Heartbeats (Action, Device, Event)
import Std.Time (Instant)

aDeviceIsAnnouncedOnce[Test]() {
  Test.assertEqual([[AnnounceAlive(phone)], []], told([(0, Beat(phone)), (60, Beat(phone))]))
}

aDeviceFallsSilentOnceAfterThreeMinutes[Test]() {
  Test.assertEqual(
    [[AnnounceAlive(phone)], [], [AnnounceSilent(phone)], []],
    told([(0, Beat(phone)), (179, Tick), (180, Tick), (181, Tick)])
  )
}

Device phone = Device("phone")

// The actions for each event, when the events come at these seconds.
Array<Array<Action>> told(Array<(Int, Event)> story) {
  (_, all) = Foldable.fold(story, (Empty.empty(), []), ((devices, before), (second, event)) -> {
    (actions, next) = Heartbeats.step(devices, Time.fromUnix(second), event)
    (next, before ++ [actions])
  })
  all
}
```

## The owner, the sources and `main`

```kelp beats/Main.kelp
/// Each line of standard input is a heartbeat from the device it names. Prints when a device comes
/// alive or falls silent.

import Heartbeats (Action, Device, Devices, Event)
import Std.Chan (Chan)
import Std.Process
import Std.Task
import Std.Time (Clock)

effect Announcer {
  announce(String line)
}

main[Go, Async]() {
  events = Chan.make(16)
  Task.scope(() -> {
    Task.start(() -> readBeats(events))
    // The clock never ends by itself: the race stops it when the owner is done.
    Time.runClock(() -> Task.race(
      () -> printing(() -> own(events, Empty.empty())),
      () -> tick(events)
    ))
  })
}

// The only task that has the state.
own[Async, Clock, Announcer](Chan<Event> events, Devices devices) {
  match Chan.receive(events) {
    Some(event) -> {
      (actions, next) = Heartbeats.step(devices, Clock.now(), event)
      Foldable.forEach(actions, perform)
      own(events, next)
    },
    None -> ()
  }
}

perform[Announcer](Action action) {
  match action {
    AnnounceAlive(Device(name)) -> Announcer.announce("${name} is alive"),
    AnnounceSilent(Device(name)) -> Announcer.announce("${name} is silent")
  }
}

// The sources only send events. The end of the input closes the channel, which ends the owner.
readBeats[Go, Async](Chan<Event> events) {
  match Process.readLine() {
    Some(name) -> {
      Chan.send(events, Beat(Device(name)))
      readBeats(events)
    },
    None -> Chan.close(events)
  }
}

tick[Async, Clock](Chan<Event> events) {
  Clock.sleep(Time.seconds(1))
  Chan.send(events, Tick)
  tick(events)
}

a printing[Go, r](a fn[Announcer, r]() action) {
  match action() {
    Announcer.announce(line) -> Process.print(line)
  }
}

theOwnerPerformsTheActions[Test, Async]() {
  events = Chan.make(2)
  Chan.send(events, Beat(Device("phone")))
  Chan.close(events)
  owner = () -> own(events, Empty.empty())
  (_, lines) = runState([], () -> match Time.runClockFrom(Time.fromUnix(0), owner) {
    Announcer.announce(line) -> State.update((all) -> all ++ [line])
  })
  Test.assertEqual(["phone is alive"], lines)
}
```

## Choices in it

- Time is a source like any other: a task that sends `Tick`, as often as you may be
  late in noticing that a time is up. `step` finds what is due, so a deadline that
  moves needs no care. A program that is mostly idle, or has to be punctual, waits
  for the next event or its next deadline with
  `Chan.select([Chan.onReceive(...), Chan.onTimeout(rest, ...)])`. Do not write
  `Task.timeout(rest, () -> Chan.receive(events))` for that: when both come
  together, the event is received and lost.
- Programs of several modules in this shape: `examples/uptime` in the Kelp
  repository, a service over HTTP, and
  [island](https://github.com/purplenoodlesoop/island/tree/main/backend).
- A caller that waits for an answer puts a channel for it into the event,
  `Ask(question, Chan<Answer> reply)`, and the owner sends the answer as an action.
- Events wait in the channel when the owner is busy, 16 of them here; then the
  sources wait too, so memory does not grow.
- With `Async` in `main`, the first Ctrl-C cancels the tasks, `using` releases what
  is held, and the program ends by the signal: a shell shows 130. A task notices at its next effect or Go
  call, so it can stop between two actions, not inside one. State that must survive is written by an action, with
  `File.replace`, before the action that tells anyone about it.
