"""Download the official pinned trace processor into the private tools directory."""
import ast
import hashlib
import json
from pathlib import Path
import sys
import urllib.request

BASE = Path(__file__).resolve().parent
PRIVATE = BASE.parents[4]/".measurement-perf-52094320270-20261227T1030"
sys.path.insert(0, str(PRIVATE/"tools"))
from perfetto.prebuilts.manifests.trace_processor_shell import TRACE_PROCESSOR_SHELL_MANIFEST


def main():
    entry = next(x for x in TRACE_PROCESSOR_SHELL_MANIFEST if x["arch"] == "windows-amd64")
    path = PRIVATE/"tools"/entry["file_name"]
    if not path.exists():
        with urllib.request.urlopen(entry["url"], timeout=120) as response:
            path.write_bytes(response.read())
    assert path.stat().st_size == entry["file_size"]
    assert hashlib.sha256(path.read_bytes()).hexdigest() == entry["sha256"]
    data = dict(package="perfetto", version="0.60.0", trace_processor=entry, verified=True)
    from perfetto.trace_processor import TraceProcessor, TraceProcessorConfig
    from perfetto.protos.perfetto.trace.perfetto_trace_pb2 import TraceConfig
    from google.protobuf import text_format
    tree = ast.parse((BASE/"attribution.py").read_text())
    config_text = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n,ast.Assign) and any(isinstance(t,ast.Name) and t.id=="CONFIG" for t in n.targets))
    parsed = text_format.Parse(config_text, TraceConfig())
    assert parsed.duration_ms == 20000
    data["offline_config_parse"] = dict(duration_ms=parsed.duration_ms, data_sources=len(parsed.data_sources), errors=0)
    empty = PRIVATE/"tools/empty.pftrace"
    empty.write_bytes(b"")
    with TraceProcessor(trace=str(empty), config=TraceProcessorConfig(bin_path=str(path))) as tp:
        data["offline_processor_ready"] = [dict(vars(row)) for row in tp.query("SELECT 1 AS ready")]
        data["thread_state_schema"] = tp.query("SELECT * FROM thread_state LIMIT 0").column_names
        data["frame_timeline_schema"] = tp.query("SELECT * FROM actual_frame_timeline_slice LIMIT 0").column_names
        sqls=[]
        tree=ast.parse((BASE/"trace-analysis.py").read_text())
        for n in ast.walk(tree):
            if isinstance(n,ast.Call) and isinstance(n.func,ast.Name) and n.func.id=="query" and len(n.args)==2:
                label=ast.literal_eval(n.args[0])
                sql=eval(compile(ast.Expression(n.args[1]),"<owned query expression>","eval"),{},dict(upid=0,capture={"pid":"0"},optional=[]))
                list(tp.query(sql))
                sqls.append(label)
        data["offline_sql_parse"] = dict(queries=len(sqls), errors=0, labels=sqls, scope="Empty trace; syntax/source availability only, not measurement correctness")
    (BASE/"tools-provenance.json").write_text(json.dumps(data, indent=2)+"\n")
    print(json.dumps(data))


if __name__ == "__main__":
    main()
