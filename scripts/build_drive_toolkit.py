"""Build Drive Toolkit (rule 440) from its own files and the shared code."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone

from assemble import ROOT, SHARED, assemble

sys.path.insert(0, str(SHARED / 'scripts'))
OUT = ROOT / 'build'
NAME = 'Drive-Toolkit'
RELEASES = 'https://github.com/TechSavageWorks/Drive-Toolkit/releases/'


def release_files(version, exe):
    """Write the release's files to dist/drive-toolkit, from the signed program."""
    out = ROOT / 'dist' / 'drive-toolkit'
    shutil.rmtree(out, ignore_errors=True)
    out.mkdir(parents=True)
    name, data, tag = NAME + '.exe', Path(exe).read_bytes(), 'v' + version
    notes = [re.sub(r'^- +', '', line).strip() for line in
             (ROOT / f'docs/releases/{version}.md').read_text(encoding='utf-8').splitlines() if line.startswith('- ')]
    # The update window shows them as plain text.
    if not 1 <= len(notes) <= 8 or any(re.search(r'\*\*|`|\]\(', note) for note in notes):
        raise ValueError('The release notes need one to eight plain bullets')
    digest = hashlib.sha256(data).hexdigest()
    (out / name).write_bytes(data)
    (out / (name + '.sha256.txt')).write_text(f'{digest}  {name}\n', encoding='ascii')
    (out / 'update-manifest.json').write_text(json.dumps({
        'schema_version': 1, 'app_id': NAME, 'version': version,
        'published_at': datetime.now(timezone.utc).isoformat(timespec='seconds').replace('+00:00', 'Z'),
        'release_url': RELEASES + 'tag/' + tag, 'notes': notes, 'details': [], 'read_more': False,
        'asset': {'name': name, 'url': f'{RELEASES}download/{tag}/{name}', 'sha256': digest, 'size': len(data)},
    }, indent=2), encoding='utf-8')
    print(f'Release files for {tag}: SHA-256 {digest}')


def main():
    args = argparse.ArgumentParser()
    args.add_argument('--tests', action='store_true', help='also build the native Windows checks')
    args.add_argument('--version', default=(ROOT / 'release/VERSION').read_text(encoding='utf-8').strip(),
                      help='build another version, to test an update from it')
    args.add_argument('--output', default=OUT / (NAME + '.exe'), type=Path)
    args.add_argument('--release', type=Path, metavar='EXE', help='only write the release files for this signed program')
    opts = args.parse_args()
    version = opts.version
    if not re.fullmatch(r'\d+\.\d+\.\d+', version):
        raise ValueError('Not a version: ' + version)
    if opts.release:
        return release_files(version, opts.release)
    OUT.mkdir(exist_ok=True)
    env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
    package = assemble(version) / 'src' / 'app'
    # Imported here, as writing the release files needs nothing of the shared code.
    from build_resources import build
    icon = OUT / 'drive-toolkit.ico'
    subprocess.run(['node', SHARED / 'scripts/windows_icon.cjs', package / 'assets/icons/drive-toolkit.svg', icon], check=True)
    resources = package / 'toolkit_windows_amd64.syso'
    resources.write_bytes(build(icon, version, manifest=package / 'drive_toolkit.manifest', internal=NAME,
                                description='Drive Toolkit', product='Drive Toolkit'))
    exe = opts.output.resolve()
    subprocess.run(['go', 'build', '-tags=drivetoolkit', '-trimpath', '-ldflags=-s -w -H=windowsgui', '-o', exe, '.'],
                   cwd=package, env=env, check=True)
    if opts.tests:
        subprocess.run(['go', 'test', '-c', '-tags=drivetoolkit', '-trimpath', '-o', OUT / 'drive-toolkit.test.exe', '.'],
                       cwd=package, env=env, check=True)
    data = exe.read_bytes()
    for script in ('Move-WindowsDrive.ps1', 'New-RescueDrive.ps1', 'Expand-WindowsDrive.ps1'):
        if (package / script).read_bytes() not in data:
            raise ValueError('Drive Toolkit is missing ' + script)
    if b'Export-ServerInventory.ps1' in data:
        raise ValueError('Unexpected console content in Drive Toolkit')
    if f'SICM_BINARY_ID|{NAME}|{version}|'.encode() not in data:
        raise ValueError('Drive Toolkit is missing its identity')
    print(f'Built {exe.name} {version} ({len(data):,} bytes)')


if __name__ == '__main__':
    main()
