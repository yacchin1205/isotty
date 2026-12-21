import Spec.Up

/-! What up's steps are for. The steps of Spec/Steps.lean prepare acts:
the user starts the agent, and the agent then does one thing or another.
Each act needs some of what the steps make, and no more; so a step is
there for the acts that need it, and only what the first act needs has to
be done before the user is let in. Lean checks that the step table says
so: a step added without a need, or one nobody needs, does not pass. -/

/-- The acts the steps prepare. -/
inductive Act
  /-- The user starts the agent in the VM, or takes up its last conversation. -/
  | userStartsAgent
  /-- The agent reads and writes the project's files. -/
  | files
  /-- The agent finds out whether the files have arrived. -/
  | syncStatus
  /-- The agent runs the project's own tools. -/
  | tools
  /-- The agent uses a service through the host's relay of it. -/
  | relay (c : Client)
  /-- The agent shows the human a URL or a file. -/
  | «show»
  /-- The agent asks for a port to be forwarded. -/
  | forward
  /-- The agent books a wake. -/
  | wake
  /-- The agent installs something to stay. -/
  | install
  /-- The agent tells the human how to use isotty. -/
  | guide
  /-- The agent reports to the human's devices. -/
  | devices
  /-- The agent rings the terminal's bell. -/
  | bell
  /-- The agent recalls what earlier VMs of the project recorded. -/
  | recall
deriving DecidableEq, Repr

/-- The clients that are relays of a service on the host. -/
def relayClients : List Client :=
  [.epweave, .github, .gitlab, .bitbucket, .redmine, .gmail, .dir, .appstore, .docker, .google, .aws, .gas, .dns, .child,
   .xcode, .ssh, .browser, .extcommand]

def allActs : List Act :=
  [.userStartsAgent, .files, .syncStatus, .tools, .show, .forward, .wake, .install, .guide, .devices, .bell,
   .recall] ++ relayClients.map .relay

/-- The clients an agent is given an MCP server of. -/
def mcpClients : List Client := [.epweave, .opeco]

/-- The VM's time zone, the host's: a process keeps the zone it started
in, so an agent started before it is set tells the time in another zone
than the human reads it in. -/
def zone : List Kind := [.timezone]

/-- What an agent starts when it starts, and does not look for again: the
MCP servers registered with it, and what they run. One put in after the
agent started is not there for that session. With them, what one of them
uses at once. -/
def atStart : List Kind :=
  -- opeco asks the person to pair as the session starts, and shows the page with the opener.
  .client .open :: mcpClients.flatMap fun c => .client c :: allAgents.map fun a => (Res.mcp a c).kind

/-- What an act needs to be there. The daemon serves the gateway from the
state the host saved, so what goes through the gateway needs that. -/
def Act.needs : Act → List Kind
  | .userStartsAgent =>
    -- `attach` finds the VM by the state the host saved; the agent is started in the workspace.
    -- `up --resume` brings the last conversation to the front with the wake client.
    [.vm, .hostState, .sshConfig, .tmuxConf, .workspace, .agentCli, .client .wake, .homeFile none] ++
      everyPath .login ++ everyPath (.homeFile ∘ some) ++ atStart ++ zone
  | .files => [.mutagen]
  | .syncStatus => [.client .sync, .mutagen]
  | .tools => [.pkg, .npmPkg, .pipPkg, .container, .postInstall]
  | .relay c => [.client c, .keepalive, .hostState]
  | .show => [.client .open, .hostState]
  | .forward => [.client .forward, .hostState]
  | .wake => [.client .wake, .client .idle, .tmuxConf, .hostState]
  | .install => [.client .runtime, .nodeRepo, .python]
  | .guide => [.client .guide]
  | .devices => [.client .opeco, .client .open]
  | .bell => allAgents.map fun a => (Res.notifySetting a).kind
  | .recall => [.auditArchives]

/-- What isotty promises of a session from its start, whatever the agent
does in it: what it does is recorded; its work is seen, so that the VM
does not stop under it; and it is told how the rest of the setup and the
sync stand, since the steps it is not made to wait for go on behind it.
Adding to this list makes the user wait for it. -/
def promised : List Kind :=
  [.auditd, .client .sync] ++ allAgents.flatMap fun a => [(Res.hook a .idle).kind, (Res.hook a .sync).kind]

def shapes : List Shape := templates.map (·.shape)

/-- The steps that make `k`, by their place in the order. -/
def makers (k : Kind) : List Nat := (List.range shapes.length).filter fun i => k ∈ (shapes.getD i ⟨[], [], [], []⟩).ensures

/-- Each step's needs are told, and each is made by a step before it. -/
def needsMet : Bool :=
  stepNeeds.length == shapes.length &&
  (List.range shapes.length).all fun i => (stepNeeds.getD i []).all fun k => (makers k).any (· < i)

theorem needs_met : needsMet = true := by decide

/-- Every act, and every promise, has the steps that make what it needs. -/
def supported : Bool := (allActs.flatMap Act.needs ++ promised).all fun k => !(makers k).isEmpty

theorem acts_supported : supported = true := by decide

/-- With what the kinds in `ks` need: the needs of the steps that make them. -/
def withNeeds (ks : List Kind) : List Kind :=
  (ks ++ ks.flatMap fun k => (makers k).flatMap fun i => stepNeeds.getD i []).eraseDups

/-- All that `ks` needs, through the steps' own needs. -/
def closure (ks : List Kind) : List Kind := (List.range shapes.length).foldl (fun acc _ => withNeeds acc) ks

/-- The steps that make something of `ks`. -/
def stepsFor (ks : List Kind) : List Nat :=
  (List.range shapes.length).filter fun i => (shapes.getD i ⟨[], [], [], []⟩).ensures.any (· ∈ ks)

/-- No step is there for nothing: each makes something that an act needs,
that is promised, or that another step needs. -/
def allServe : Bool :=
  let wanted := closure (allActs.flatMap Act.needs ++ promised)
  (stepsFor wanted).length == shapes.length

set_option maxRecDepth 100000 in
theorem every_step_serves : allServe = true := by decide

/-- The steps the user waits for: those that make what starting the agent
needs, or what is promised of the session from its start. -/
def firstSteps : List Nat := stepsFor (closure (Act.needs .userStartsAgent ++ promised))

set_option maxRecDepth 100000 in
/-- The steps the table has the user wait for are those, no more and no
fewer, and they come before every other. -/
theorem first_exact : firstDeclared = firstSteps ∧ firstDeclared = List.range firstDeclared.length := by decide
