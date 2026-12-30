---- MODULE DatabaseSync ----
EXTENDS Integers, FiniteSets

\* A sync job writes the chunks its preview found, one target transaction per
\* chunk, and records each outcome in WhoDB's own store afterwards. The two
\* stores share no transaction, so a crash can fall between the two writes.
\* All jobs here sync the same source into the same target.
CONSTANTS Jobs, Chunks,
          LockOnWriter,  \* the job lock lives on the connection that writes
          Recheck,       \* a chunk is compared with its preview under row locks
          CommitFirst    \* the outcome is recorded after the target commit

VARIABLES target, mark, status, lock, rowLock, pc, cur, wrote, touched, overwrote
vars == <<target, mark, status, lock, rowLock, pc, cur, wrote, touched, overwrote>>

\* target[c]: "old" as previewed, "new" as the source, "ext" changed by others.
Init == /\ target = [c \in Chunks |-> "old"]
        /\ mark = [j \in Jobs |-> [c \in Chunks |-> "pending"]]
        /\ status = [j \in Jobs |-> "ready"] /\ lock = 0
        /\ rowLock = [c \in Chunks |-> 0]
        /\ pc = [j \in Jobs |-> "idle"] /\ cur = [j \in Jobs |-> 0]
        /\ wrote = {} /\ touched = {} /\ overwrote = FALSE

\* Starting and resuming are the same step: pending chunks are the checkpoint.
Start(j) == /\ status[j] \in {"ready","stopped"} /\ lock = 0
            /\ lock' = j /\ status' = [status EXCEPT ![j] = "running"]
            /\ UNCHANGED <<target,mark,rowLock,pc,cur,wrote,touched,overwrote>>

Pick(j) == /\ status[j] = "running" /\ pc[j] = "idle"
           /\ \E c \in Chunks: /\ mark[j][c] = "pending" /\ cur' = [cur EXCEPT ![j] = c]
                               /\ mark' = IF CommitFirst THEN mark
                                          ELSE [mark EXCEPT ![j][c] = "done"]
           /\ pc' = [pc EXCEPT ![j] = "check"]
           /\ UNCHANGED <<target,status,lock,rowLock,wrote,touched,overwrote>>

\* A chunk that already equals the source is one whose record a crash lost.
Check(j) ==
    LET c == cur[j]
        found == IF Recheck THEN target[c] ELSE "old" IN
    /\ pc[j] = "check" /\ rowLock[c] = 0
    /\ IF found = "old"
       THEN /\ rowLock' = IF Recheck THEN [rowLock EXCEPT ![c] = j] ELSE rowLock
            /\ pc' = [pc EXCEPT ![j] = "commit"] /\ UNCHANGED <<mark,cur>>
       ELSE /\ mark' = [mark EXCEPT ![j][c] = IF found = "new" THEN "done" ELSE "skipped"]
            /\ pc' = [pc EXCEPT ![j] = "idle"] /\ cur' = [cur EXCEPT ![j] = 0]
            /\ UNCHANGED rowLock
    /\ UNCHANGED <<target,status,lock,wrote,touched,overwrote>>

Commit(j) ==
    LET c == cur[j] IN
    /\ pc[j] = "commit"
    /\ overwrote' = (overwrote \/ target[c] = "ext")
    /\ target' = [target EXCEPT ![c] = "new"] /\ wrote' = wrote \cup {c}
    /\ rowLock' = [rowLock EXCEPT ![c] = IF @ = j THEN 0 ELSE @]
    /\ pc' = [pc EXCEPT ![j] = "record"]
    /\ UNCHANGED <<mark,status,lock,cur,touched>>

Record(j) == /\ pc[j] = "record" /\ mark' = [mark EXCEPT ![j][cur[j]] = "done"]
             /\ pc' = [pc EXCEPT ![j] = "idle"] /\ cur' = [cur EXCEPT ![j] = 0]
             /\ UNCHANGED <<target,status,lock,rowLock,wrote,touched,overwrote>>

Finish(j) == /\ status[j] = "running" /\ pc[j] = "idle"
             /\ \A c \in Chunks: mark[j][c] # "pending"
             /\ status' = [status EXCEPT ![j] = "finished"]
             /\ lock' = IF lock = j THEN 0 ELSE lock
             /\ UNCHANGED <<target,mark,rowLock,pc,cur,wrote,touched,overwrote>>

\* Stop, a lost connection and a server restart all abandon the open transaction.
Halt(j) == /\ status[j] = "running" /\ status' = [status EXCEPT ![j] = "stopped"]
           /\ lock' = IF lock = j THEN 0 ELSE lock
           /\ rowLock' = [c \in Chunks |-> IF rowLock[c] = j THEN 0 ELSE rowLock[c]]
           /\ pc' = [pc EXCEPT ![j] = "idle"] /\ cur' = [cur EXCEPT ![j] = 0]
           /\ UNCHANGED <<target,mark,wrote,touched,overwrote>>

\* A lock on its own connection can vanish while the writer keeps going.
LoseLock(j) == /\ ~LockOnWriter /\ lock = j /\ lock' = 0
               /\ UNCHANGED <<target,mark,status,rowLock,pc,cur,wrote,touched,overwrote>>

External(c) == /\ rowLock[c] = 0 /\ target[c] # "ext"
               /\ target' = [target EXCEPT ![c] = "ext"] /\ touched' = touched \cup {c}
               /\ UNCHANGED <<mark,status,lock,rowLock,pc,cur,wrote,overwrote>>

Next == \/ \E j \in Jobs: \/ Start(j) \/ Pick(j) \/ Check(j) \/ Commit(j)
                          \/ Record(j) \/ Finish(j) \/ Halt(j) \/ LoseLock(j)
        \/ \E c \in Chunks: External(c)

NoOverwrittenChange == ~overwrote
OneRunningJob == Cardinality({j \in Jobs: status[j] = "running"}) <= 1
\* "done" means the chunk really was written; "skipped" that others changed it.
HonestRecord == \A j \in Jobs, c \in Chunks:
                  /\ mark[j][c] = "done" => c \in wrote
                  /\ mark[j][c] = "skipped" => c \in touched
NothingMissed == \A j \in Jobs: status[j] = "finished" =>
                   \A c \in Chunks: c \in wrote \cup touched
====
