# cli

Shared configuration and error handling for the melange CLI.

## Responsibility

This package provides infrastructure shared across CLI commands:

- **Configuration loading** - Discovers and parses `melange.yaml` with proper precedence (flags > env > config > defaults)
- **Exit codes** - Standardized exit codes for different failure modes
- **Error wrapping** - Typed errors that carry exit codes for proper CLI behavior

## Architecture Role

```
main.go
       │
       ├── internal/cli (config, errors)
       │
       └── individual command handlers
```

The CLI commands use this package to:
1. Load configuration from `melange.yaml` or environment
2. Build database connection strings
3. Return structured errors with appropriate exit codes

## Key Components

- `Config` - Top-level configuration struct: schema path, database, generate, migrate and doctor settings, the `sql` section (the SQL API exposure: `sql.relations`, `sql.functions`; environments cannot override it), `default_environment` and named `environments`
- `LoadConfig()` - Discovers config file by walking up to `.git` boundary
- `ExitError` - Error type carrying exit code for `os.Exit()`
- Exit code constants (`ExitConfig`, `ExitSchemaParse`, `ExitDBConnect`)

## Configuration Precedence

1. CLI flags (highest)
2. Environment variables (`MELANGE_*`)
3. Config file (`melange.yaml`)
4. Defaults (lowest)

### MEL-006 — Map state and missing values to wildcard relations

`generate tuples` accepts explicit state lists and null checks alongside
foreign keys. For a ticket with an owner and wildcard relations `open` and
`unassigned`, a mapping can look like this.

```yaml
mapping:
  types:
    ticket:
      relations:
        owner: { column: owner_id }
      states:
        status:
          open: [New, Reopened]
      missing:
        unassigned: owner_id
```

Each state is compared with the column's PostgreSQL text representation.
An unlisted state or NULL never matches a value list. Only an explicit
`missing` entry matches NULL. The compiler requires a single direct wildcard
subject for each conditional relation. Use these facts as conditions in
the model with the relevant ownership or membership relation. A wildcard
on its own applies to every subject of that type. As with explicit
`relations`, supplying either section disables implicit relation discovery
for that type.

### MEL-007 — Read a model without a database

Run `melange --no-update-check schema parse < permissions.fga` to print
OpenFGA JSON. It uses the same DSL parser and reference checks as migration
generation. The output preserves intersections, unions, relation references
and tuple traversals before SQL normalization. This command accepts one
complete schema through stdin.

### MEL-008 — Association views

A model type can collect direct edges from several sources, including
views. Add named views alongside the default mapping in the same file.

```yaml
mapping:
  types:
    group: {relations: {lead: {column: owner}}}
  views:
    - schema: membership
      view: group_facts
      sources:
        - type: group
          table: members
          id: team
          relations:
            lead: {column: employee, when: {active: true, blocked: false}}
        - type: group
          table: managers
          id: team
          relations:
            lead: {column: employee}
```

Each additional view uses its schema for its sources and destination.
Name the object ID and select forward edges explicitly. Foreign key
discovery applies only to the default mapping. Boolean conditions are
combined with AND. NULL matches neither true nor false. The caller
controls which views are exposed to the policy engine.

MEL-009 shares a materialized CTE across branches of one association
view that read the same source. The query evaluates each repeated
source once. Single-use inputs and primary mappings retain their direct
scans, allowing predicates to reach the original table.
