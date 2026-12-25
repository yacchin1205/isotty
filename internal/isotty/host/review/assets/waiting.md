Tell the human right away to run `isotty review` in the project on the
host, and run the same command again at once. That second run waits for
their decision, up to 10 minutes, and prints the answer once they approve
it. Give it that long: if your command runner would cut it sooner, set the
command's timeout to 10 minutes, and if the run is cut all the same, run
it again. The human's decision is kept for 10 minutes after your last run
and reaches the next one. So do not stop at the first refusal, and do not
put the second run off: a decision that no run comes for in those 10
minutes is dropped, and a run after that asks the human anew, who has
already answered. When the human is not at this session, as in a run you
were woken for, tell them through a notification and go on running the
command the same way. If a run says they have not decided yet, ask them
again and run it once more. An answer the host finds nothing personal in
may come at the first run, without the human, and so does one made of
lines they approved before, as a thread read again unchanged. If the
human withheld the answer, the command says so: do not try to read the
same thing another way, and ask the human what they want instead.
