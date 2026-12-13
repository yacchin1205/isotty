# up specification

`isotty up` runs the steps in `upSteps`
([internal/isotty/upsteps.go](../internal/isotty/upsteps.go)). The effects
each step declares are generated into `Spec/Steps.lean`, and `lake build`
proves that one `up` that is not interrupted reaches every step, for every
configuration, whatever earlier `up`s stopped part way did. CI builds it, and
`go test` fails when `Steps.lean` is not the table.

`Spec/Acts.lean` says what the steps are for: the acts they prepare, what
each act needs, and what isotty promises of a session from its start. From
that and from what each step says it needs, Lean works out which steps the
user waits for before they are let into the VM, and checks that the table
marks exactly those, that they come first, that each step's needs are made
by a step before it, and that no step is there for nothing. A new step
needs an act that needs it, or it does not pass.

After changing the table, run
`go test ./internal/isotty -run TestSpecSteps -update` and `lake build` here.
If Lean fails, the new order breaks what the proof needs.

The proof takes as given what it cannot check: that a step's check and
command do what its declared effects say, that what an earlier `up` left
running in the VM ends before the next `up` starts its steps, and that the
saved agent homes change only at `down`.
