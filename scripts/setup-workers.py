#!/usr/bin/env python3
"""Install private worker dependencies on macOS or Linux; no provider credentials."""
import argparse
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--data-dir', required=True)
parser.add_argument('--transcription', action='store_true', help='Install the offline speech model and backend')
args = parser.parse_args()
root = Path(args.data_dir).expanduser().resolve()
assets = Path(__file__).resolve().parents[1]/'internal/processing/assets/python'
platform_id = ('macos-' if platform.system() == 'Darwin' else 'linux-') + platform.machine()
runtimes = root/'runtimes'
environment = runtimes/platform_id/'python'
if not (environment/'bin/python3').exists(): subprocess.run([sys.executable,'-m','venv',str(environment)],check=True)
python = str(environment/'bin/python3')
subprocess.run([python,'-m','pip','install','-r',str(assets/'requirements.txt')],check=True)
if args.transcription:
    apple = platform.system() == 'Darwin' and platform.machine() == 'arm64'
    subprocess.run([python,'-m','pip','install','mlx-whisper' if apple else 'faster-whisper>=1.1,<2'],check=True)
    models = runtimes/'models';models.mkdir(parents=True,exist_ok=True)
    if apple:
        tools = runtimes/platform_id/'transcription-bin';tools.mkdir(parents=True,exist_ok=True)
        for name in ('ffmpeg','ffprobe'):
            source=shutil.which(name)
            if not source: raise SystemExit('Install ffmpeg (including ffprobe) first.')
            target=tools/name
            if not target.exists():target.symlink_to(source)
        subprocess.run([python,'-c',"from huggingface_hub import snapshot_download;import sys;snapshot_download('mlx-community/whisper-large-v3-turbo',local_dir=sys.argv[1])",str(models/'whisper-large-v3-turbo')],check=True)
    else:
        subprocess.run([python,'-c',"from faster_whisper.utils import download_model;import sys;download_model('turbo',output_dir=sys.argv[1])",str(models/'whisper-large-v3-turbo-ct2')],check=True)
root.mkdir(parents=True,exist_ok=True)
config = root/'worker-runtime.json'
config.write_text(json.dumps({'Python':python,'Runtimes':str(runtimes)},indent=2)+'\n')
config.chmod(0o600)
print('Worker runtime configured:',config)
