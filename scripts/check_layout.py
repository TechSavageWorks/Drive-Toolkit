"""Reject clutter in the repository's root and an AGENTS.md that is too long."""
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
ALLOWED = {'.gitattributes', '.gitignore', '.gitmodules', 'README.md', 'AGENTS.md', 'CLAUDE.md', 'DEVELOPMENT_HANDOFF.md',
           '.github', 'docs', 'release', 'scripts', 'shared', 'src'}


def violations(paths):
    return sorted(p for p in paths if p.split('/')[0] not in ALLOWED or p.endswith(('.pyc', '.exe', '.syso', '.zip')))


def main():
    paths = subprocess.check_output(['git', 'ls-files', '-z'], cwd=ROOT).decode().split('\0')
    if bad := violations([p for p in paths if p]):
        raise SystemExit('Unexpected files: ' + ', '.join(bad))
    for name, limit in (('AGENTS.md', 16000), ('CLAUDE.md', 2000)):
        size = len((ROOT / name).read_text(encoding='utf-8'))
        if size > limit:
            raise SystemExit(f'{name} has {size:,} characters (limit {limit:,}): move details to docs/agents/rules/')
    print('Repository layout verified.')


if __name__ == '__main__':
    main()
