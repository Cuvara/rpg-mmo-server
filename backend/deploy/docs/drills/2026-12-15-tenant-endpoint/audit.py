#!/usr/bin/env python3
"""Syntax/JSON/identifier audit; remove only the explicitly named private directory."""
import json
import os
from pathlib import Path
import py_compile
import re
import shutil
import subprocess

here = Path(__file__).resolve().parent
private = Path(os.environ['DRILL_PRIVATE_DIR']).resolve()
assert private.parent == Path(os.environ['TEMP']).resolve()
assert private.name.startswith('tep1215-operator-') and not private.is_symlink()
env_file = private / 'source/backend/deploy/tenant/state/retired/tep1215.env'
secrets = [v.strip('\"\'') for k, v in
           (l.split('=', 1) for l in env_file.read_text().splitlines() if '=' in l and not l.startswith('#'))
           if re.search('SECRET|PASSWORD|TOKEN|KEY|DB_URL', k) and len(v) >= 8]
pattern = r'\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|\b(?:sg|sgr|i)-[0-9a-f]{8,17}\b|(?<![a-fA-F0-9])[0-9]{12}(?![a-fA-F0-9])|\b[a-zA-Z0-9.-]+\.compute\.amazonaws\.com\b'
files = [p for p in here.rglob('*') if p.is_file() and '__pycache__' not in p.parts]
files.append(here.with_suffix('.md'))
secret_hits = []
identifier_hits = []
json_count = 0
python_count = 0
for path in files:
    text = path.read_text(encoding='utf-8-sig')
    if any(value in text for value in secrets):
        secret_hits.append(path.name)
    if re.search(pattern, text):
        identifier_hits.append(path.name)
    if path.suffix == '.json':
        json.loads(text)
        json_count += 1
    if path.suffix == '.py':
        py_compile.compile(str(path), doraise=True)
        python_count += 1
rg = subprocess.run(['rg', '-n', '--pcre2', pattern, str(here), str(here.with_suffix('.md')),
                     '-g', '!*.pyc'], capture_output=True)
assert rg.returncode == 1, 'identifier grep found a match or failed'
assert not secret_hits and not identifier_hits
result = {'text_files_scanned': len(files), 'python_files_compiled': python_count,
          'syntax_errors': 0, 'json_documents_parsed': json_count,
          'secret_patterns': len(secrets), 'secret_matches': secret_hits,
          'identifier_matches': identifier_hits, 'rg_exit': rg.returncode,
          'rg_command': ['rg', '-n', '--pcre2', pattern, '<evidence-directory>',
                         '<drill-record.md>', '-g', '!*.pyc']}
for cache in here.rglob('__pycache__'):
    assert cache.resolve().is_relative_to(here) and not cache.is_symlink()
    shutil.rmtree(cache)
shutil.rmtree(private)
result['private_operator_directory_removed'] = not private.exists()
(here / 'audit.json').write_text(json.dumps(result, indent=2) + '\n')
print(json.dumps(result, indent=2))
