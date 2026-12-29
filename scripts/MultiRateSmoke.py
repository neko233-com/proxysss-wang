"""Independent fixed route rate budgets and aggregate metric outcomes."""
import argparse
import queue
import threading
import time
from pathlib import Path
from ChunkSmoke import start,stop,raw
from RouteSmoke import server,req,records

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin,worker=server('A');child=None;reader=None;metrics=queue.Queue()
    try:
        upstream=f'127.0.0.1:{origin.server_port}'
        flags=('--slots','4','--rate','1','--burst','1','--metrics-ms','1000','--route',f'other.local|/|{upstream}','--route',f'localhost|/free|{upstream}|0|0','--route',f'localhost|/burst|{upstream}|1|2')
        child,port=start(args.binary,origin,flags)
        def collect():
            for line in child.stderr:metrics.put(line)
        reader=threading.Thread(target=collect,daemon=True);reader.start()
        def check(path,host,status):
            received=raw(port,req(path,host).encode())
            assert received.startswith(f'HTTP/1.1 {status} '.encode()),received
            if status==429:assert b'\r\nRetry-After: 1\r\n' in received
        check('/one','localhost',200);check('/limited','localhost',429)
        check('/two','other.local',200);check('/limited','other.local',429)
        check('/free/one','localhost',200);check('/free/two','localhost',200)
        check('/burst/one','localhost',200);check('/burst/two','localhost',200);check('/burst/limited','localhost',429)
        check('/other','unknown.local',404)
        assert [r[2] for r in records]==['/one','/two','/free/one','/free/two','/burst/one','/burst/two'],records
        until=time.monotonic()+3;observed=False
        while time.monotonic()<until:
            line=metrics.get(timeout=max(.1,until-time.monotonic()))
            if not line.startswith('metrics '):continue
            values=dict(x.split('=',1) for x in line.split()[1:])
            if values['completed']=='6':
                expected={'requests':'10','admitted':'6','limited':'3','rejected':'1','completed':'6','failures':'0','status_2xx':'6'}
                assert all(values.get(k)==v for k,v in expected.items()),values;observed=True;break
        assert observed
        print('independent route admission: inherited independent buckets, explicit unlimited and burst override, 10 attempts/6 admitted/3 limited/1 rejected, exact origin ledger and aggregate metrics')
    finally:
        stop(child)
        if reader:reader.join(1)
        origin.shutdown();origin.server_close();worker.join(3)
if __name__=='__main__':main()
