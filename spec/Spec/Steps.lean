-- Generated from the step table in internal/isotty/upsteps.go by
-- `go test ./internal/isotty -run TestSpecSteps -update`. Do not edit.
import Spec.Model

/-- The steps of up before the restore, in order. -/
def before : List (Template Config) :=
  [ step [.vm, .hostState]
  , step [.hostState] (rerun := true)
  , step [.workspace]
  , step [.nodeRepo, .pkg "nodejs"] (cond := (·.node))
  , step [] (each := fun a => [.agentCli a]) (cond := (!·.agents.isEmpty))
  ]

/-- The steps of up after the restore, in order. -/
def after : List (Template Config) :=
  [ homeT
  , step [.sshConfig] (rerun := true)
  , step [.auditd] (rerun := true)
  , step [.timezone] (cond := (·.timezone))
  , step [.pkg "tmux", .tmuxConf] (rerun := true)
  , step [.client .idle, .mergeScript, .pkg "python3-tomli-w"] (each := fun a => [.hook a .idle]) (cond := (!·.agents.isEmpty)) (rerun := true)
  , step [.client .wake] (each := fun a => [.skill a .wake]) (cond := (!·.agents.isEmpty)) (rerun := true)
  , step [.client .sync, .mergeScript, .pkg "python3-tomli-w"] (each := fun a => [.skill a .sync, .hook a .sync]) (rerun := true)
  , step [.client .epweave, .keepalive, .mergeScript, .pkg "python3-tomli-w"] (each := fun a => [.skill a .epweave, .mcp a .epweave]) (cond := (fun cfg => decide (.epweave ∈ cfg.clients))) (rerun := true)
  , step [.client .open] (each := fun a => [.skill a .open]) (rerun := true)
  , opecoT
  , perName .pkg .pkg (fun _ => rfl) (·.pkgs)
  , perName .npmPkg .npmPkg (fun _ => rfl) (·.npms)
  , step [.python] (cond := (·.python))
  , perName .pipPkg .pipPkg (fun _ => rfl) (·.pips)
  , perName .container .container (fun _ => rfl) (·.containers)
  , step [.auditArchives] (each := fun a => [.skill a .audit]) (cond := (·.archives))
  , step [.sshWrappers] (rerun := true)
  , step [.client .github, .keepalive, .pkg "git"] (each := fun a => [.skill a .github]) (cond := (fun cfg => decide (.github ∈ cfg.clients))) (rerun := true)
  , step [.client .gitlab, .keepalive, .pkg "git"] (each := fun a => [.skill a .gitlab]) (cond := (fun cfg => decide (.gitlab ∈ cfg.clients))) (rerun := true)
  , step [.client .bitbucket, .keepalive, .pkg "git"] (each := fun a => [.skill a .bitbucket]) (cond := (fun cfg => decide (.bitbucket ∈ cfg.clients))) (rerun := true)
  , step [.client .redmine, .keepalive] (each := fun a => [.skill a .redmine]) (cond := (fun cfg => decide (.redmine ∈ cfg.clients))) (rerun := true)
  , step [.client .gmail, .keepalive] (each := fun a => [.skill a .gmail]) (cond := (fun cfg => decide (.gmail ∈ cfg.clients))) (rerun := true)
  , step [.client .dir, .keepalive] (each := fun a => [.skill a .dir]) (cond := (fun cfg => decide (.dir ∈ cfg.clients))) (rerun := true)
  , step [.client .appstore, .keepalive] (each := fun a => [.skill a .appstore]) (cond := (fun cfg => decide (.appstore ∈ cfg.clients))) (rerun := true)
  , step [.client .docker, .keepalive] (each := fun a => [.skill a .docker]) (cond := (fun cfg => decide (.docker ∈ cfg.clients))) (rerun := true)
  , step [.client .google, .keepalive] (each := fun a => [.skill a .google]) (cond := (fun cfg => decide (.google ∈ cfg.clients))) (rerun := true)
  , step [.client .aws, .keepalive] (each := fun a => [.skill a .aws]) (cond := (fun cfg => decide (.aws ∈ cfg.clients))) (rerun := true)
  , step [.client .gas, .keepalive] (each := fun a => [.skill a .gas]) (cond := (fun cfg => decide (.gas ∈ cfg.clients))) (rerun := true)
  , step [.client .dns, .keepalive] (each := fun a => [.skill a .dns]) (cond := (fun cfg => decide (.dns ∈ cfg.clients))) (rerun := true)
  , step [.client .child, .keepalive] (each := fun a => [.skill a .child]) (cond := (fun cfg => decide (.child ∈ cfg.clients))) (rerun := true)
  , step [.client .xcode, .keepalive] (each := fun a => [.skill a .xcode]) (cond := (fun cfg => decide (.xcode ∈ cfg.clients))) (rerun := true)
  , step [.client .ssh, .keepalive] (each := fun a => [.skill a .ssh]) (cond := (fun cfg => decide (.ssh ∈ cfg.clients))) (rerun := true)
  , step [.client .browser, .keepalive] (each := fun a => [.skill a .browser]) (cond := (fun cfg => decide (.browser ∈ cfg.clients))) (rerun := true)
  , step [.client .extcommand, .keepalive] (each := fun a => [.skill a .extcommand]) (cond := (fun cfg => decide (.extcommand ∈ cfg.clients))) (rerun := true)
  , step [.mergeScript, .pkg "python3-tomli-w"] (each := fun a => [.notifySetting a]) (cond := (!·.agents.isEmpty)) (rerun := true)
  , step [.client .forward] (each := fun a => [.skill a .forward]) (rerun := true)
  , step [.client .guide] (each := fun a => [.skill a .guide]) (rerun := true)
  , step [.client .runtime] (each := fun a => [.skill a .runtime]) (rerun := true)
  , step [.mutagen] (rerun := true)
  , step [.postInstall] (cond := (·.postInstall)) (rerun := true)
  ]

/-- The steps' names, the restore among them, in order. -/
def stepNames : List String :=
  [ "Making the VM run"
  , "Saving local state"
  , "Preparing the workspace"
  , "Installing Node.js"
  , "Installing agents"
  , "Restoring saved agent homes"
  , "Copying the host's home files"
  , "Refreshing SSH config"
  , "Configuring audit"
  , "Setting the time zone"
  , "Preparing tmux"
  , "Making the VM stop without agent work"
  , "Installing wake client"
  , "Installing sync status client"
  , "Installing ep_weave client"
  , "Installing browser opener"
  , "opeco"
  , "Installing packages"
  , "Installing npm packages"
  , "Installing Python"
  , "Installing pip requirements"
  , "Installing container engines"
  , "Restoring audit archives"
  , "Preparing SSH wrappers"
  , "Installing GitHub client"
  , "Installing GitLab client"
  , "Installing Bitbucket client"
  , "Installing Redmine client"
  , "Installing Gmail client"
  , "Installing directory client"
  , "Installing App Store Connect client"
  , "Installing Docker client"
  , "Installing Google client"
  , "Installing AWS client"
  , "Installing Apps Script client"
  , "Installing DNS client"
  , "Installing child VM client"
  , "Installing Xcode client"
  , "Setting up SSH hosts"
  , "Installing browser client"
  , "Installing external commands"
  , "Making the agents ring the terminal bell"
  , "Installing forward client"
  , "Installing the guide to isotty"
  , "Installing runtime client"
  , "Starting sync session"
  , "Running post-install script"
  ]

/-- What each step needs another to have made, in the same order: a step
done in the VM needs the VM. -/
def stepNeeds : List (List Kind) :=
  [ []
  , []
  , [.vm]
  , [.vm]
  , [.vm, .nodeRepo]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm, .nodeRepo]
  , [.vm]
  , [.vm, .python]
  , [.vm]
  , [.vm]
  , []
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm]
  , [.vm, .sshConfig, .sshWrappers, .workspace]
  , [.vm, .mutagen]
  ]

/-- The steps the user waits for before they are let in, by their place. -/
def firstDeclared : List Nat := [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16]
