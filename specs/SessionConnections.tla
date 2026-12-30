---- MODULE SessionConnections ----
EXTENDS Integers, FiniteSets

\* One browser session holds several source connections, one row each. Every
\* write transaction starts with a write, so SQLite's single writer lock is held
\* before it decides anything. Readers take no lock and use two queries.
\* Logging in again to a target the session already holds reuses its connection.
\* Preconfigured profiles are left out: their ID never changes between logins.
CONSTANTS Clients, Conns, Sessions, WriteFirst, ReuseSame

VARIABLES live, dead, rows, cookie, writer, pc, op, sess, conn, seen, same, served, expected
vars == <<live, dead, rows, cookie, writer, pc, op, sess, conn, seen, same, served, expected>>

\* Connections 1 and 2 are two logins to one target, each with its own new ID.
SameTarget(a,b) == a = b \/ {a,b} = {1,2}
\* The ID a login of k is stored under, given the connections already held.
StoredAs(k,held) == LET twins == {h \in held: SameTarget(h,k)} IN
                    IF ReuseSame /\ twins # {} THEN CHOOSE h \in twins: TRUE ELSE k

Init == /\ live = {1} /\ dead = {} /\ cookie = 1 /\ writer = 0
        /\ rows = [s \in Sessions |-> IF s = 1 THEN {1} ELSE {}]
        /\ expected = rows
        /\ pc = [c \in Clients |-> "idle"] /\ op = [c \in Clients |-> "none"]
        /\ sess = [c \in Clients |-> 0] /\ conn = [c \in Clients |-> 0]
        /\ seen = [c \in Clients |-> FALSE] /\ same = [c \in Clients |-> 0]
        /\ served = [c \in Clients |-> 0]

\* A request captures the cookie and the connection header its tab sent.
Begin(c,o,k) ==
    /\ pc[c] = "idle" /\ cookie # 0
    /\ op' = [op EXCEPT ![c] = o] /\ conn' = [conn EXCEPT ![c] = k]
    /\ sess' = [sess EXCEPT ![c] = cookie] /\ served' = [served EXCEPT ![c] = 0]
    /\ seen' = [seen EXCEPT ![c] = FALSE]
    /\ pc' = [pc EXCEPT ![c] = IF o = "query" THEN "readSession" ELSE "start"]
    /\ UNCHANGED <<live,dead,rows,cookie,writer,same,expected>>

ReadSession(c) ==
    /\ pc[c] = "readSession" /\ seen' = [seen EXCEPT ![c] = sess[c] \in live]
    /\ pc' = [pc EXCEPT ![c] = "readConn"]
    /\ UNCHANGED <<live,dead,rows,cookie,writer,op,sess,conn,same,served,expected>>

ReadConn(c) ==
    /\ pc[c] = "readConn"
    /\ served' = [served EXCEPT ![c] =
         IF seen[c] /\ conn[c] \in rows[sess[c]] THEN conn[c] ELSE 0]
    /\ pc' = [pc EXCEPT ![c] = "idle"] /\ op' = [op EXCEPT ![c] = "none"]
    /\ sess' = [sess EXCEPT ![c] = 0] /\ seen' = [seen EXCEPT ![c] = FALSE]
    /\ UNCHANGED <<live,dead,rows,cookie,writer,conn,same,expected>>

\* The liveness check of a login is the row count of its first UPDATE. With
\* WriteFirst = FALSE it is a plain read made before the lock is taken.
CheckUnlocked(c) ==
    /\ ~WriteFirst /\ pc[c] = "start" /\ seen' = [seen EXCEPT ![c] = sess[c] \in live]
    /\ same' = [same EXCEPT ![c] = StoredAs(conn[c], rows[sess[c]])]
    /\ pc' = [pc EXCEPT ![c] = "lock"]
    /\ UNCHANGED <<live,dead,rows,cookie,writer,op,sess,conn,served,expected>>

Acquire(c) ==
    /\ writer = 0 /\ writer' = c
    /\ \/ /\ WriteFirst /\ pc[c] = "start"
          /\ seen' = [seen EXCEPT ![c] = sess[c] \in live]
          /\ same' = [same EXCEPT ![c] = StoredAs(conn[c], rows[sess[c]])]
       \/ /\ pc[c] = "lock" /\ UNCHANGED <<seen,same>>
    /\ pc' = [pc EXCEPT ![c] = "commit"]
    /\ UNCHANGED <<live,dead,rows,cookie,op,sess,conn,served,expected>>

\* Clearing what the request captured only keeps the state space small.
Finish(c) == /\ writer' = 0 /\ pc' = [pc EXCEPT ![c] = "idle"]
             /\ op' = [op EXCEPT ![c] = "none"] /\ sess' = [sess EXCEPT ![c] = 0]
             /\ conn' = [conn EXCEPT ![c] = 0] /\ seen' = [seen EXCEPT ![c] = FALSE]
             /\ same' = [same EXCEPT ![c] = 0] /\ UNCHANGED served

\* A login whose session vanished gets a new session, never the old one.
CommitLogin(c) ==
    /\ writer = c /\ pc[c] = "commit" /\ op[c] = "login"
    /\ IF seen[c]
       THEN /\ rows' = [rows EXCEPT ![sess[c]] = @ \cup {same[c]}]
            /\ expected' = [expected EXCEPT ![sess[c]] = @ \cup {StoredAs(conn[c], @)}]
            /\ live' = live \cup {sess[c]} /\ UNCHANGED <<dead,cookie>>
       ELSE \E n \in Sessions \ (live \cup dead):
              /\ live' = live \cup {n} /\ cookie' = n /\ UNCHANGED dead
              /\ rows' = [rows EXCEPT ![n] = {conn[c]}]
              /\ expected' = [expected EXCEPT ![n] = {conn[c]}]
    /\ Finish(c)

EndSession(s) == /\ live' = live \ {s} /\ dead' = dead \cup ({s} \cap live)
                 /\ cookie' = IF cookie = s THEN 0 ELSE cookie

\* Removing the last connection ends the session in the same transaction.
CommitRemove(c) ==
    LET s == sess[c]  left == rows[s] \ {conn[c]} IN
    /\ writer = c /\ pc[c] = "commit" /\ op[c] = "remove"
    /\ rows' = [rows EXCEPT ![s] = left]
    /\ expected' = [expected EXCEPT ![s] = @ \ {conn[c]}]
    /\ IF left = {} THEN EndSession(s) ELSE UNCHANGED <<live,dead,cookie>>
    /\ Finish(c)

\* Logout and expiry cleanup both delete the session and all of its rows.
CommitLogout(c) ==
    /\ writer = c /\ pc[c] = "commit" /\ op[c] = "logout"
    /\ rows' = [rows EXCEPT ![sess[c]] = {}]
    /\ expected' = [expected EXCEPT ![sess[c]] = {}]
    /\ EndSession(sess[c]) /\ Finish(c)

\* Sliding the expiry is an UPDATE, which cannot recreate a deleted row.
CommitRefresh(c) ==
    /\ writer = c /\ pc[c] = "commit" /\ op[c] = "refresh"
    /\ UNCHANGED <<live,dead,rows,cookie,expected>> /\ Finish(c)

Next == \E c \in Clients:
          \/ \E o \in {"query","login","remove","logout","refresh"}, k \in Conns: Begin(c,o,k)
          \/ ReadSession(c) \/ ReadConn(c) \/ CheckUnlocked(c) \/ Acquire(c)
          \/ CommitLogin(c) \/ CommitRemove(c) \/ CommitLogout(c) \/ CommitRefresh(c)

NoLostOrRevivedConnection == rows = expected
NoRevivedSession == live \cap dead = {}
NoOrphanConnections == \A s \in Sessions: rows[s] # {} => s \in live
NoEmptySession == \A s \in live: rows[s] # {}
NoDuplicateConnections ==
    \A s \in Sessions: \A a, b \in rows[s]: SameTarget(a,b) => a = b
OnlyRequestedConnection == \A c \in Clients: served[c] \in {0, conn[c]}
====
