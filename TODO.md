# TODO

## Sync between two databases

Only Postgres supports it today. A source type opts in with the `SupportsSync`
trait in `core/src/sourcecatalog/catalog.go`, and its plugin implements
`dbsync.Driver` (see `core/src/plugins/postgres/sync_*.go`).

- [ ] MySQL and MariaDB
- [ ] SQLite
- [ ] CockroachDB and YugabyteDB (check advisory locks and catalog differences first)
- [ ] TiDB
- [ ] ClickHouse and DuckDB (data only, they have no row locks)
- [ ] MongoDB (documents and indexes)

## Server tools for other databases

Only Postgres supports the Tools menu today (backup, clone, activity, health,
slow queries, users, search, scripts, schedules). A source type opts in with the
`SupportsTools` trait, and its plugin has to implement `dbtools.Driver` (see
`core/src/plugins/postgres/tools_*.go`).

- [ ] MySQL and MariaDB (`mysqldump` and `mysql` in the image)
- [ ] ClickHouse
