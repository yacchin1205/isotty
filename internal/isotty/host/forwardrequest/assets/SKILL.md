---
name: isotty-forward
description: Make a web app, a notebook server or any service listening in this VM open in the human's browser on their host, by asking them to forward its port with the isotty-forward command. Use whenever the human is to open, try or look at something served from this VM, instead of telling them to run ssh -L or docker -p themselves.
---

# isotty-forward

The human's host reaches a port of this VM only through a forward. Ask for one rather than explaining SSH or port publishing to the human.

- `isotty-forward list` shows the forwards there are: `VM port 8888 -> http://localhost:18888/` means a service listening on port 8888 here is open at `http://localhost:18888/` in the human's browser.
- `isotty-forward request <port> --name <name> --reason '<what they will open>'` asks the human to add one. It waits up to ten minutes while they decide in `isotty review` on the host, and prints the address on the host. Tell the human, before you run it, that a request is waiting for them there.
  - The port on the host is the human's choice, and often differs from the port here. Give them the URL with the host's port that the command printed, with any path and token the service needs.
  - Exit code 2 means the human has not decided yet: tell them to run `isotty review` in the project, and run the same request again after.
  - A declined request is the human's decision; do not work around it.
- Listen on `127.0.0.1` or `0.0.0.0` in this VM; the forward reaches the VM's loopback. A container needs its port published on the VM, such as `docker run -p 127.0.0.1:8888:8888`.
- A port that is forwarded already is answered at once with its address, without asking again.
