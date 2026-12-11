---
name: isotty-runtime
description: Install a package or tool this VM needs, with apt, npm or pip, or Docker, so that it is still there after the VM is made again. Use whenever you install something the work will need later, instead of apt-get install, npm install -g or pip install alone.
---

# isotty-runtime

This VM is made again from the project's settings at `isotty up`, after `isotty down` too; what is installed by hand is gone then. `isotty-runtime` installs now and records it in `.isotty/`, so every `up` installs it again. The human edits the same settings with `isotty runtime` on the host, and sees what you record in the project's diff.

- `isotty-runtime show` shows what the project installs.
- `isotty-runtime apt add <package>...` installs Ubuntu packages.
- `isotty-runtime npm enable --node <major>` installs Node.js of that major version, then `isotty-runtime npm add <package[@version]>...` installs global npm packages, such as `firebase-tools`.
- `isotty-runtime pip enable --python <version>` makes a Python environment of that version, which `python3`, `python` and `pip` run from then on, then `isotty-runtime pip add <requirement>...` installs into it, such as `pypdf` or `requests==2.*`. Ubuntu's own `/usr/bin/python3` is left to the system.
- `isotty-runtime container add docker` installs Docker.
- `remove` stops installing an entry at `up`; what is installed stays until the VM is made again.

Record what the project's work needs, not what you try once: a one-off install for an experiment can be done directly and left out. A package installed again at `up` keeps the version it got first; give a version in the entry when it matters.
