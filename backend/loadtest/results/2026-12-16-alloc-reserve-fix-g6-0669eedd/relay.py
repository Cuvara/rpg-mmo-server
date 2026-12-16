"""Same-method TLS passthrough: alternate new connections between two gateways."""
import asyncio
import json
from pathlib import Path
import signal

OUT=Path(__file__).resolve().parent/'relay-evidence.json'
counts=[0,0]
errors=[]
active=0

def save():
    OUT.write_text(json.dumps(dict(accepted=sum(counts),per_gateway=counts,errors=errors,active=active),indent=2)+'\n')

def reset():
    global counts, errors
    if active:
        raise RuntimeError('cannot reset with active connections')
    counts=[0,0]; errors=[]; save()

async def copy(src,dst):
    try:
        while chunk:=await src.read(65536):
            dst.write(chunk); await dst.drain()
    finally:
        dst.close()

async def accept(reader,writer):
    global active
    i=sum(counts)%2
    counts[i]+=1; active+=1; save()
    try:
        upstream_r,upstream_w=await asyncio.open_connection('127.0.0.1',[8000,18001][i])
        await asyncio.gather(copy(reader,upstream_w),copy(upstream_r,writer))
    except (ConnectionResetError,BrokenPipeError):
        pass
    except Exception as exc:
        errors.append(type(exc).__name__)
    finally:
        writer.close(); active-=1; save()

async def main():
    loop=asyncio.get_running_loop()
    loop.add_signal_handler(signal.SIGUSR1,reset)
    server=await asyncio.start_server(accept,'0.0.0.0',18000)
    save()
    async with server:
        await server.serve_forever()

asyncio.run(main())
