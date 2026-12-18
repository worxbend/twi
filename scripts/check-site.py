#!/usr/bin/env python3
"""Check the microsite for broken asset paths, dangling fragment or label targets, images without alt,
and inline code that the page's Content-Security-Policy blocks.

It also checks the Markdown docs: every relative link and #fragment in the repository's Markdown
resolves, and docs/index.md links every docs/*.md page."""
import argparse
from html.parser import HTMLParser
from pathlib import Path
import re
import unicodedata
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
        self.inline_code = []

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
        self.collect_inline_code(line, tag, attributes)

    def collect_inline_code(self, line, tag, attributes):
        # The CSP in site/index.html has no 'unsafe-inline', so browsers refuse to run or apply these.
        if tag == 'style':
            self.inline_code.append((line, '<style> element; move it to styles.css'))
        if tag == 'script' and not attributes.get('src'):
            self.inline_code.append((line, 'inline <script>; move it to a .js file'))
        if 'style' in attributes:
            self.inline_code.append((line, 'style attribute; use a class in styles.css'))
        for name in attributes:
            if name.startswith('on'):
                self.inline_code.append((line, f'{name} handler attribute; use addEventListener'))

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
    for line, description in references.inline_code:
        problems.append(f'{page}:{line}: CSP blocks inline code: {description}')
    return problems


# Markdown checked for links: the top-level files, docs/ and the GitHub community files.
MARKDOWN_GLOBS = ('*.md', 'docs/**/*.md', '.github/**/*.md')
DOCS_INDEX = ROOT / 'docs' / 'index.md'
FENCE = re.compile(r'^\s*(```|~~~)')
CODE_SPAN = re.compile(r'`[^`]*`')
MARKDOWN_LINK = re.compile(r'\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)')
HTML_LINK = re.compile(r'\b(?:href|src)="([^"]+)"')
HEADING = re.compile(r'^#{1,6}\s+(.*?)\s*#*\s*$')
HTML_ANCHOR = re.compile(r'<a\s+(?:id|name)="([^"]+)"')


def prose_lines(path):
    """Yield (line number, text) outside fenced code blocks."""
    fenced = False
    for number, line in enumerate(path.read_text(encoding='utf-8').split('\n'), 1):
        if FENCE.match(line):
            fenced = not fenced
        elif not fenced:
            yield number, line


def heading_slug(text):
    """GitHub's anchor for a heading: lower case, markup, punctuation and symbols dropped, spaces as -."""
    text = re.sub(r'\[([^\]]*)\]\([^)]*\)', r'\1', re.sub(r'<[^>]+>', '', text)).replace('`', '').lower()
    return ''.join('-' if ch == ' ' else ch for ch in text
                   if ch in ' -_' or unicodedata.category(ch)[0] in 'LN' or unicodedata.category(ch) == 'Mn')


def markdown_anchors(path):
    anchors, seen = set(), {}
    for _, line in prose_lines(path):
        heading = HEADING.match(line)
        if heading:
            slug = heading_slug(heading.group(1))
            anchors.add(f'{slug}-{seen[slug]}' if slug in seen else slug)
            seen[slug] = seen.get(slug, 0) + 1
        anchors.update(HTML_ANCHOR.findall(line))
    return anchors


def markdown_links(path):
    """Yield (line number, target, resolved file) for every relative link in path."""
    for number, line in prose_lines(path):
        text = CODE_SPAN.sub('', line)
        for target in MARKDOWN_LINK.findall(text) + HTML_LINK.findall(text):
            parts = urlsplit(target)
            if not parts.scheme and not parts.netloc:
                yield number, target, (path.parent / unquote(parts.path)).resolve() if parts.path else path


def docs_problems():
    problems, anchors, indexed = [], {}, set()
    files = sorted({path for pattern in MARKDOWN_GLOBS for path in ROOT.glob(pattern)})
    for path in files:
        for line, target, resolved in markdown_links(path):
            fragment = unquote(urlsplit(target).fragment)
            if path == DOCS_INDEX:
                indexed.add(resolved)
            if not resolved.exists():
                problems.append(f'{path.relative_to(ROOT)}:{line}: link target does not exist: {target}')
            elif fragment and resolved.suffix == '.md':
                if resolved not in anchors:
                    anchors[resolved] = markdown_anchors(resolved)
                if fragment not in anchors[resolved]:
                    problems.append(f'{path.relative_to(ROOT)}:{line}: {resolved.relative_to(ROOT)} has no heading or anchor #{fragment}')
    for page in sorted((ROOT / 'docs').glob('*.md')):
        if page != DOCS_INDEX and page.resolve() not in indexed:
            problems.append(f'{DOCS_INDEX.relative_to(ROOT)}: does not link {page.relative_to(ROOT)}')
    return problems, len(files)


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
    doc_problems, doc_count = docs_problems()
    if problems or doc_problems:
        raise SystemExit('\n'.join(problems + doc_problems))
    checked = len(references.local_paths) + len(references.fragments) + len(references.label_targets)
    print(f'Checked {checked} site references in {args.page} and the links of {doc_count} Markdown files')


if __name__ == '__main__':
    main()
