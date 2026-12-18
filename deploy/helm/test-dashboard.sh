#!/usr/bin/env bash
# Checks the Grafana dashboard against a real Prometheus: every query of every
# panel must parse and answer. With --data, every query must also have data,
# which proves the panels show something on a stand that had traffic; the
# third argument is a regex of queries that may legitimately be empty.
#
#   deploy/helm/test-dashboard.sh http://localhost:9091 --data '5\.\.'
set -euo pipefail
url=${1:?prometheus url}
want_data=${2:-}
allow_empty=${3:-}
dash=$(cd "$(dirname "$0")" && pwd)/aifolio-chart/dashboards/aifolio.json
python3 - "$url" "$want_data" "$allow_empty" "$dash" <<'PY'
import json, re, sys, urllib.parse, urllib.request
url, want_data = sys.argv[1], sys.argv[2] == '--data'
allow_empty = re.compile(sys.argv[3] if len(sys.argv) > 3 and sys.argv[3] else r'(?!)')
with open(sys.argv[4]) as f:
    dash = json.load(f)
assert dash['uid'] == 'aifolio' and dash['title'] == 'AIFolio', 'identity'
panels = [p for p in dash['panels'] if 'targets' in p]
failed = 0
for p in panels:
    for t in p['targets']:
        q = urllib.parse.urlencode({'query': t['expr']})
        try:
            with urllib.request.urlopen(f'{url}/api/v1/query?{q}', timeout=10) as r:
                res = json.load(r)
        except Exception as e:  # noqa: BLE001
            res = {'status': 'error', 'error': str(e)}
        ok = res.get('status') == 'success'
        n = len((res.get('data') or {}).get('result') or []) if ok else 0
        if not ok:
            print('BAD', repr(p['title']), '[' + t['refId'] + ']', res.get('error'), ':', t['expr'])
            failed += 1
            continue
        empty_ok = (not want_data) or n or allow_empty.search(t['expr'])
        mark = 'ok ' if empty_ok else 'BAD'
        if not empty_ok:
            failed += 1
        print(f"{mark} {p['title']!r} [{t['refId']}] series={n}: {t['expr']}")
total = sum(len(p["targets"]) for p in panels)
print(f"dashboard: {len(panels)} panels, {total} queries, {failed} failed")
sys.exit(1 if failed else 0)
PY
