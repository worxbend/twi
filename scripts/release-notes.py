#!/usr/bin/env python3
"""Extract a tagged release's changelog section without shell evaluation; a prerelease without one gets [Unreleased]."""
import argparse
from pathlib import Path
import re


def section(changelog, name):
    """Return the stripped body of the `## [name]` section, or None without one."""
    match = re.search(r'^## \[' + re.escape(name) + r'\][^\n]*\n(?P<body>.*?)(?=^## \[|\Z)', changelog, re.MULTILINE | re.DOTALL)
    return match['body'].strip() if match else None


def release_notes(changelog, tag):
    if not re.fullmatch(r'v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?', tag):
        raise ValueError('release tag must be a semantic version prefixed with v')
    body = section(changelog, tag[1:])
    if body is None and '-' in tag:
        # A prerelease such as v0.20.0-rc.1 comes before its dated section.
        body = section(changelog, 'Unreleased')
    if not body:
        raise ValueError('tagged release has no changelog notes')
    return body + '\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--tag', required=True)
    parser.add_argument('--changelog', type=Path, default=Path('CHANGELOG.md'))
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    try:
        notes = release_notes(args.changelog.read_text(), args.tag)
    except (OSError, ValueError) as error:
        parser.error(str(error))
    args.output.write_text(notes)


if __name__ == '__main__':
    main()
