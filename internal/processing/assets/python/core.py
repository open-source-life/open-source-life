"""Shared archive record helpers for drop-in collectors."""
import re

ROOT = __import__("worker_paths").DATA


def clean(name):
    """Sanitize a group or partition name."""
    name = re.sub(r'[\\/:*?"<>|#^\[\]\n\r\t]+', " ", str(name or "")).strip(" .")
    return re.sub(r"\s+", " ", name)[:80] or "untitled"


def record(time, rid, text):
    """Format one record line; extra lines are indented, ^id closes the item."""
    lines = str(text).replace("\r", "").strip("\n").split("\n")
    body = [f"- {time[:16]} {lines[0]}"] + [f"  {l}" if l.strip() else "" for l in lines[1:]]
    return "\n".join(body) + f" ^{re.sub(r'[^A-Za-z0-9-]', '-', str(rid))}"


def read_records(path):
    """Read existing records from a partition."""
    from record_store import database_root
    if path.suffix == '.jsonl' or database_root(path):
        from structured_archive import read_rows, decode
        return [decode(row) for row in read_rows(path)]
    out = []
    for line in path.read_text(encoding="utf-8").split("\n")[2:] if path.exists() else []:
        if line.startswith("- "):
            out.append(line)
        elif out:
            out[-1] += "\n" + line
    return [r.rstrip("\n") for r in out]


def rid_of(rec):
    return rec.rsplit("^", 1)[-1]
