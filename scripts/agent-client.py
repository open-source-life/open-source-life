#!/usr/bin/env python3
"""Small standard-library client; scheduling stays with the calling agent."""
import argparse,json,os,urllib.request,urllib.error
from pathlib import Path

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--data-dir',type=Path,default=Path.home()/'Library/Application Support/open-source-life')
    parser.add_argument('--credentials',type=Path,help='Private JSON file containing the agent token')
    sub=parser.add_subparsers(dest='command',required=True)
    sub.add_parser('sources')
    push=sub.add_parser('push');push.add_argument('source');push.add_argument('file',type=Path)
    args=parser.parse_args();token=os.environ.get('OSL_AGENT_TOKEN')
    if args.credentials:token=json.loads(args.credentials.read_text()).get('token')
    if not token:parser.error('Set OSL_AGENT_TOKEN or supply --credentials')
    url=(args.data_dir/'service-url').read_text().strip()
    from urllib.parse import urlparse,quote
    parsed=urlparse(url)
    if parsed.scheme!='http' or parsed.hostname not in ('127.0.0.1','::1','localhost'):parser.error('service-url must be a local HTTP address')
    body=None;path='/api/v1/sources'
    if args.command=='push':
        body=args.file.read_bytes();json.loads(body)
        path+='/'+quote(args.source,safe='')+'/batches'
    request=urllib.request.Request(url+path,data=body,headers={'Authorization':'Bearer '+token,'Content-Type':'application/json'})
    try:
        with urllib.request.urlopen(request,timeout=130) as response:print(response.read().decode())
    except urllib.error.HTTPError as exc:
        print(exc.read().decode());raise SystemExit(1)

if __name__=='__main__':main()
