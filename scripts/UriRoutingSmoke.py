#!/usr/bin/env python3
"""Independent raw HTTP1 routing query syntax gate, bounded loopback only."""
from pathlib import Path
import sys
from RouteSmoke import server, records, lock, req
from ChunkSmoke import start, stop, raw

def main():
    binary=Path(sys.argv[1]).resolve();a,wa=server('A');b,wb=server('B');child=None
    try:
        child,port=start(binary,a,('--route',f'localhost|/api/v2|127.0.0.1:{b.server_port}','--slots','4'))
        good=[('/api/v2?name=%E6%B5%8B%E8%AF%95&x=%2f%25%3F%23','B'),('/api/v2x?x=%2Fapi%2Fv2','A'),('/api/v2/a?x=%2e%2e%2fstop+ok','B'),('/api?x=%7e','A')]
        for target,tag in good:assert raw(port,req(target).encode()).endswith(tag.encode()),target
        with lock:assert [(r[2],r[0]) for r in records]==good
        bad=['/api/v2?x=%','/api/v2?x=%1','/api/v2?x=%gg','/api/v2?x=%0b','/api/v2?x=%1F','/api/v2?x=%7F','/api/v2?x=%00','/api/v2?x=%0d%0a','/api/v2?x=%&a=1','/api/v2%2Fhidden?x=1','/api/v2/%2e%2e/hidden','/api/v2//hidden','/api/v2/../hidden','//localhost/api/v2']
        for target in bad:assert raw(port,req(target).encode()).startswith(b'HTTP/1.1 400 '),target
        # A bad first frame cannot make its pipelined successor reach an origin.
        response=raw(port,(req('/api/v2?x=%0G',close=False)+req('/api/v2/after')).encode());assert response.startswith(b'HTTP/1.1 400 ') and response.count(b'HTTP/1.1 ')==1
        with lock:assert len(records)==len(good),records
        assert raw(port,req('/api/v2/recovered?x=%20').encode()).endswith(b'B')
        with lock:assert records[-1][2]=='/api/v2/recovered?x=%20' and len(records)==len(good)+1
        print('query syntax exact 4 valid preserved/routed, 14 malformed/ambiguous rejected + invalid pipeline no origin, recovery PASS')
    finally:
        stop(child);a.shutdown();b.shutdown();a.server_close();b.server_close();wa.join(3);wb.join(3)
if __name__=='__main__':main()
