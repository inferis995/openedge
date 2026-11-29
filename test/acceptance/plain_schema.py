"""Print the base schema without its TimescaleDB statements, for a plain
Postgres: the write acceptance run (run.sh) needs the tables, not the
historian's hypertables and continuous aggregates. core-api's own migrations
already tolerate the extension's absence."""
import re
import sys

TIMESCALE = re.compile(r"timescaledb|create_hypertable|add_compression_policy|"
                       r"add_continuous_aggregate_policy|add_retention_policy|tag_history_1[mhd]\b",
                       re.IGNORECASE)

for path in sys.argv[1:]:
    text = open(path, encoding="utf-8").read()
    # Statements end with ';' at the end of a line; the schema files have no
    # function bodies that would contain one.
    for stmt in re.split(r";\s*\n", text):
        body = "\n".join(l for l in stmt.splitlines() if not l.strip().startswith("--")).strip()
        if not body or TIMESCALE.search(body):
            continue
        print(body + ";\n")
