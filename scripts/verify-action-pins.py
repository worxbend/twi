#!/usr/bin/env python3
"""Check immutable workflow pins; --online also verifies upstream release tags.

Every external `uses:` names a full commit and the release it came from, as
`owner/repo@<40-hex commit> # vX.Y.Z`, the form Dependabot and Renovate write
and bump. One action resolves to one tag and commit across all workflows.
"""
import argparse
from pathlib import Path
import re
import subprocess

parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--online',action='store_true')
args=parser.parse_args()
root=Path(__file__).resolve().parents[1]
pins={}
count=0
for workflow in sorted((root/'.github/workflows').glob('*.yml')):
    for action,commit,tag in re.findall(r'uses:[ \t]*([^\s@]+)@([^\s#]+)(?:[ \t]+#[ \t]*(\S+))?',workflow.read_text()):
        if not re.fullmatch(r'[a-f0-9]{40}',commit):
            raise SystemExit(f'{workflow.name}: {action} is not pinned to a full commit')
        if not re.fullmatch(r'v\d+\.\d+\.\d+',tag):
            raise SystemExit(f'{workflow.name}: {action}@{commit} lacks its "# vX.Y.Z" release comment')
        seen=pins.setdefault(action,(tag,commit))
        if seen!=(tag,commit):
            raise SystemExit(f'{workflow.name}: {action} is {tag} {commit}, another workflow pins {seen[0]} {seen[1]}')
        count+=1
if args.online:
    for action,(tag,commit) in sorted(pins.items()):
        ref='refs/tags/'+tag
        repo='/'.join(action.split('/')[:2])
        result=subprocess.check_output(['git','ls-remote','https://github.com/'+repo+'.git',ref,ref+'^{}'],text=True)
        refs={line.split()[1]:line.split()[0] for line in result.splitlines()}
        actual=refs.get(ref+'^{}',refs.get(ref))
        if actual is None:
            raise SystemExit(f'{action}: upstream has no tag {tag}')
        if actual!=commit:
            raise SystemExit(f'{action}: upstream {tag} resolves to {actual}, not the pinned {commit}')
print(f'Verified {count} immutable workflow action references'+(' against upstream tags' if args.online else ''))
