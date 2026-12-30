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
