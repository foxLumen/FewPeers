import { execFile } from "node:child_process";
import { join } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);

// Let the real core initialize the database, then seed just the snapshot fields
// needed by an Electron test. This helper runs only in the test's temporary home.
export async function seedSQLiteWorkspace(core, home, fields) {
  const path = join(home, "Library", "Application Support", "FewPeers", "workspace.sqlite");
  const seed = `
from contextlib import closing
from hashlib import sha256
import json
from pathlib import Path
import sqlite3
import subprocess
import sys

core, home, path, fields = sys.argv[1:]
env = dict(HOME=home, CFFIXED_USER_HOME=home, TMPDIR=home, PATH="/usr/bin:/bin", LANG="en_US.UTF-8")
request = json.dumps(dict(id="seed", method="snapshot", params={})) + "\\n"
result = subprocess.run([core], cwd=home, env=env, input=request, text=True, encoding="utf-8",
                        stdout=subprocess.PIPE, check=True, timeout=12)
response = json.loads(result.stdout)
assert response.get("id") == "seed" and "result" in response, response
with closing(sqlite3.connect(Path(path).as_uri() + "?mode=rw", uri=True)) as db, db:
    original, = db.execute("SELECT data FROM workspace WHERE singleton=1").fetchone()
    state = json.loads(original)
    state.update(json.loads(fields))
    raw = json.dumps(state, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    db.execute("UPDATE workspace SET data=?, digest=? WHERE singleton=1", (raw, sha256(raw).digest()))
`;
  await run("python3", ["-I", "-c", seed, core, home, path, JSON.stringify(fields)]);
  return path;
}
