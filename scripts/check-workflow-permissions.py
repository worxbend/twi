#!/usr/bin/env python3
"""Fail when a workflow grants write permissions at the top level or the release build can restore a shared cache."""
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / '.github' / 'workflows'
RELEASE_WORKFLOW = 'release.yml'
READ_ONLY_SHORTHANDS = {'read-all', '{}'}
WRITE_GRANT = re.compile(r'(?:^|[\s{,])[\w-]+:\s*write\b|\bwrite-all\b')
TOP_LEVEL_PERMISSIONS = re.compile(r'permissions:(?P<inline>[^#]*)(?:#.*)?')
SETUP_GO = re.compile(r'uses:\s*actions/setup-go@')
CACHE_DISABLED = re.compile(r'cache:\s*false\s*(?:#.*)?$')


def indentation(line):
    return len(line) - len(line.lstrip(' '))


def is_content(line):
    stripped = line.strip()
    return bool(stripped) and not stripped.startswith('#')


def top_level_permissions(lines):
    """Return the text of the workflow-level permissions block, or None when the key is absent."""
    for index, line in enumerate(lines):
        match = TOP_LEVEL_PERMISSIONS.fullmatch(line.rstrip())
        if not match:
            continue
        block = [match['inline'].strip()]
        for following in lines[index + 1:]:
            if is_content(following) and indentation(following) == 0:
                break
            if is_content(following):
                block.append(following.split('#', 1)[0].strip())
        return '\n'.join(part for part in block if part)
    return None


def permission_problems(name, lines):
    permissions = top_level_permissions(lines)
    if permissions is None:
        return [f'{name}: no top-level permissions block; declare read-only defaults']
    if permissions in READ_ONLY_SHORTHANDS:
        return []
    if WRITE_GRANT.search(permissions):
        return [f'{name}: top-level permissions grant write; move write scopes to the job that needs them']
    return []


def step_lines(lines, uses_index):
    """Return the lines of the step whose `uses:` key sits at uses_index."""
    start = uses_index
    while start > 0 and not lines[start].lstrip().startswith('- '):
        start -= 1
    step_indent = indentation(lines[start])
    end = start + 1
    while end < len(lines) and (not is_content(lines[end]) or indentation(lines[end]) > step_indent):
        end += 1
    return lines[start:end]


def release_cache_problems(name, lines):
    problems = []
    for index, line in enumerate(lines):
        if SETUP_GO.search(line) and not any(CACHE_DISABLED.search(step.strip()) for step in step_lines(lines, index)):
            problems.append(f'{name}:{index + 1}: actions/setup-go must set cache: false; release builds must not restore caches other refs wrote')
    return problems


def main():
    problems = []
    workflows = sorted(WORKFLOWS.glob('*.yml'))
    for workflow in workflows:
        lines = workflow.read_text(encoding='utf-8').splitlines()
        problems += permission_problems(workflow.name, lines)
        if workflow.name == RELEASE_WORKFLOW:
            problems += release_cache_problems(workflow.name, lines)
    if problems:
        raise SystemExit('\n'.join(problems))
    print(f'Verified least-privilege permissions in {len(workflows)} workflows')


if __name__ == '__main__':
    main()
