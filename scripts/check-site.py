#!/usr/bin/env python3
"""Check the microsite for broken asset paths, dangling fragment or label targets, and images without alt."""
import argparse
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
# scripts/build-site.sh copies docs/assets/ to assets/ next to the page.
ASSETS_PREFIX = 'assets/'
ASSETS_DIR = ROOT / 'docs' / 'assets'
PATH_ATTRIBUTES = ('href', 'src', 'content')


class SiteReferences(HTMLParser):
    """Collect element ids and the references that must resolve against them or the file system."""

    def __init__(self):
        super().__init__()
        self.ids = set()
        self.fragments = []
        self.label_targets = []
        self.local_paths = []
        self.images_without_alt = []

    def handle_starttag(self, tag, attrs):
        attributes = dict(attrs)
        line = self.getpos()[0]
        if attributes.get('id'):
            self.ids.add(attributes['id'])
        if tag == 'img' and 'alt' not in attributes:
            self.images_without_alt.append((line, attributes.get('src', '')))
        if tag == 'label' and attributes.get('for'):
            self.label_targets.append((line, attributes['for']))
        for name in PATH_ATTRIBUTES:
            self.collect_reference(line, name, attributes.get(name))

    def collect_reference(self, line, name, reference):
        if not reference:
            return
        if name == 'href' and reference.startswith('#'):
            if len(reference) > 1:
                self.fragments.append((line, unquote(reference[1:])))
            return
        if name == 'content' and not reference.startswith(ASSETS_PREFIX):
            return
        if is_local_path(reference):
            self.local_paths.append((line, reference))


def is_local_path(reference):
    parts = urlsplit(reference)
    return not parts.scheme and not parts.netloc and bool(parts.path)


def resolve_local_path(site_dir, reference):
    path = unquote(urlsplit(reference).path).lstrip('/')
    if path.startswith(ASSETS_PREFIX):
        return ASSETS_DIR / path[len(ASSETS_PREFIX):]
    return site_dir / path


def site_problems(page, references):
    problems = []
    for line, reference in references.local_paths:
        if not resolve_local_path(page.parent, reference).is_file():
            problems.append(f'{page}:{line}: asset path does not exist: {reference}')
    for line, target in references.fragments:
        if target not in references.ids:
            problems.append(f'{page}:{line}: link target #{target} has no element with that id')
    for line, target in references.label_targets:
        if target not in references.ids:
            problems.append(f'{page}:{line}: label for="{target}" has no element with that id')
    for line, source in references.images_without_alt:
        problems.append(f'{page}:{line}: img {source!r} has no alt attribute')
    return problems


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('page', type=Path, help='HTML page to check, for example site/index.html')
    args = parser.parse_args()
    try:
        markup = args.page.read_text(encoding='utf-8')
    except OSError as error:
        parser.error(str(error))
    references = SiteReferences()
    references.feed(markup)
    references.close()
    problems = site_problems(args.page, references)
    if problems:
        raise SystemExit('\n'.join(problems))
    checked = len(references.local_paths) + len(references.fragments) + len(references.label_targets)
    print(f'Checked {checked} site references in {args.page}')


if __name__ == '__main__':
    main()
