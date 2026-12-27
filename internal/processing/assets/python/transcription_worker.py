"""Local Whisper inference worker.

No network requests. Decode to a temporary file and recognize bounded chunks so
long meetings do not require their whole waveform/spectrogram in memory.
"""
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
RUNTIME = __import__('worker_paths').RUNTIMES/(('macos-' if platform.system()=='Darwin' else 'linux-')+platform.machine())
sys.path.insert(0,str(RUNTIME/'transcription-packages'))
os.environ.update(HF_HUB_OFFLINE='1', TRANSFORMERS_OFFLINE='1', TOKENIZERS_PARALLELISM='false',
                  NUMBA_CACHE_DIR=str(Path(tempfile.gettempdir())/'open-source-life-numba'))
from transcription_store import Store, fingerprint


def perform(root, path):
    if platform.system() != 'Darwin' or platform.machine() != 'arm64':
        return perform_portable(root, path)
    import numpy as np
    path = Path(path)
    digest = fingerprint(path)
    cached = Store(root).cached(digest)
    if cached: return cached
    ffmpeg, ffprobe = RUNTIME/'transcription-bin/ffmpeg', RUNTIME/'transcription-bin/ffprobe'
    model = __import__('worker_paths').RUNTIMES/'models/whisper-large-v3-turbo'
    if not ffmpeg.is_file() or not ffprobe.is_file() or not (model/'weights.safetensors').is_file():
        return {'error':'Local transcription runtime is missing. Restore the bundled Whisper model and tools.', 'permanent':True}
    probe = subprocess.run([str(ffprobe),'-v','error','-protocol_whitelist','file,pipe',
                            '-show_entries','stream=codec_type','-of','json',str(path)],capture_output=True,check=True,timeout=30)
    base = {'digest':digest,'model':'mlx-community/whisper-large-v3-turbo','text':'','segments':[],'language':''}
    if not any(s.get('codec_type')=='audio' for s in json.loads(probe.stdout).get('streams',[])):
        return dict(base,status='no_audio')
    with tempfile.TemporaryDirectory(prefix='open-source-life-transcription-') as directory:
        wave = Path(directory)/'audio.f32'
        subprocess.run([str(ffmpeg),'-v','error','-nostdin','-threads','2','-protocol_whitelist','file,pipe','-i',str(path),'-map','0:a:0',
                        '-vn','-f','f32le','-ac','1','-ar','16000','-y',str(wave)],
                       stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,check=True,timeout=7200)
        count = wave.stat().st_size//4
        if not count: return dict(base,status='no_speech',duration=0)
        samples = np.memmap(wave,dtype=np.float32,mode='r')
        base['duration'] = count/16000
        chunk_size, overlap = 300*16000, 2*16000
        segments, languages = [], []
        for start in range(0,count,chunk_size):
            end = min(count,start+chunk_size)
            begin = max(0,start-overlap)
            audio = np.array(samples[begin:min(count,end+overlap)],copy=True)
            # Silence guard prevents hallucinated phrases on empty tracks.
            if not audio.size or np.max(np.abs(audio)) < 0.0001: continue
            import mlx_whisper
            result = mlx_whisper.transcribe(audio,path_or_hf_repo=str(model),task='transcribe',language=None,
                                            verbose=None,condition_on_previous_text=False)
            languages.append(result.get('language',''))
            for segment in result.get('segments',[]):
                a, b = float(segment['start'])+begin/16000,float(segment['end'])+begin/16000
                # Overlap gives recognition context; midpoint ownership avoids duplicate segments.
                if not start/16000 <= (a+b)/2 < end/16000: continue
                text = segment['text'].strip()
                if text: segments.append({'start':max(0,a),'end':min(base['duration'],b),'text':text})
        base.update(segments=segments,text=' '.join(s['text'] for s in segments),language=','.join(dict.fromkeys(filter(None,languages))))
        return dict(base,status='complete' if segments else 'no_speech')


def perform_portable(root, path):
    digest=fingerprint(Path(path)); cached=Store(root).cached(digest)
    if cached:return cached
    import av
    with av.open(str(path)) as container:
        if not container.streams.audio:
            return {'digest':digest,'status':'no_audio','text':'','segments':[],'language':'','model':'whisper-large-v3-turbo'}
    from faster_whisper import WhisperModel
    model_path=__import__('worker_paths').RUNTIMES/'models/whisper-large-v3-turbo-ct2'
    if not model_path.exists():return {'error':'Install the portable Whisper model with workers setup','permanent':True}
    model=WhisperModel(str(model_path),device='cpu',compute_type='int8',cpu_threads=2,local_files_only=True)
    parts,info=model.transcribe(str(path),vad_filter=True,condition_on_previous_text=False)
    segments=[{'start':p.start,'end':p.end,'text':p.text.strip()} for p in parts if p.text.strip()]
    return {'digest':digest,'status':'complete' if segments else 'no_speech','text':' '.join(p['text'] for p in segments),'segments':segments,'language':info.language,'duration':info.duration,'model':'whisper-large-v3-turbo'}
