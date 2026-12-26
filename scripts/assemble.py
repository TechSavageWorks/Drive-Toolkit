"""Put the program together in build/tree: the shared code from the main
application's repository (the folder shared, a submodule at one fixed commit)
with this repository's src/app on top. Go builds and tests run in there; edit
the files here, never in build/tree."""
import argparse
from pathlib import Path
import re
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[1]
SHARED = ROOT / 'shared'
TREE = ROOT / 'build' / 'tree'
APP = Path('src/app')
TOOLKIT_ONLY = re.compile(r'^//go:build .*(?<!!)\bdrivetoolkit\b')


def wanted(path):
    """Whether a shared file of src belongs in the program."""
    if path.parts[:2] != APP.parts or path.parts[2] == 'nativeui':
        return path.parts[1] != 'driver'
    if path.name.endswith('_test.go') or path.parts[2] == 'testdata':
        return False  # the main application's own checks run in its repository
    if path.suffix == '.go' and len(path.parts) == 3:
        # Until the main application's repository lets go of Drive Toolkit's files.
        first = (SHARED / path).read_text(encoding='utf-8').split('\n', 1)[0]
        return not TOOLKIT_ONLY.match(first)
    return True


def files(folder, below):
    names = subprocess.check_output(['git', '-c', 'core.quotepath=off', 'ls-files', '-z', '--cached', '--others', '--exclude-standard', below],
                                    cwd=folder).decode().split('\0')
    return [Path(n) for n in names if n and (folder / n).is_file()]


def assemble(version=None):
    if not (SHARED / 'go.mod').is_file():
        raise SystemExit('The shared code is missing. Run: git submodule update --init')
    plan = {p: SHARED / p for p in files(SHARED, 'src') if wanted(p)}
    plan.update({Path(n): SHARED / n for n in ('go.mod', 'go.sum')})
    plan.update({p: ROOT / p for p in files(ROOT, 'src')})
    TREE.mkdir(parents=True, exist_ok=True)
    for old in [p for p in TREE.rglob('*') if p.is_file()]:
        if old.relative_to(TREE) not in plan:
            old.unlink()
    for name, source in plan.items():
        data = source.read_bytes()
        if name == APP / 'main.go':
            # The program has its own version, apart from the main application's.
            version = version or (ROOT / 'release/VERSION').read_text(encoding='utf-8').strip()
            text, found = re.subn(r'(appVersion\s*=\s*")[^"]+"', rf'\g<1>{version}"', data.decode())
            if found != 1:
                raise ValueError('appVersion was not found in main.go')
            data = text.encode()
        target = TREE / name
        # An unchanged file keeps its date, so Go does not build it again.
        if not target.is_file() or target.read_bytes() != data:
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
    return TREE


if __name__ == '__main__':
    argparse.ArgumentParser(description=__doc__).parse_args()
    print('Assembled', assemble())
