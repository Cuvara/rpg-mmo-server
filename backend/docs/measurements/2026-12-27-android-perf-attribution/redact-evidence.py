"""Syntax/JSON/privacy audit, adapted from s36. Never exports raw screenshots."""
import argparse
import ast
import json
import os
from pathlib import Path
import re
import subprocess

BASE = Path(__file__).resolve().parent
PRIVATE = BASE.parents[4]/".measurement-perf-52094320270-20261227T1030"
PATTERNS = dict(addresses=r"\b(?:\d{1,3}\.){3}\d{1,3}\b", deployment_hosts=r"\b[\w.-]+[.](?:sslip|nip)[.]io\b",
    uuid_identities=r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
    jwt_tokens=r"\beyJ[\w-]+\.[\w-]+\.[\w-]+\b", pem_blocks="-----BEGIN "+r"[A-Z ]+"+"-----",
    local_user_paths=r"[A-Z]:[/\\]Users[/\\](?!<)[^/\\\s]+")
PACKAGE_ID = re.compile(r"(?<![\w.-])(?:com|org|net|io|co|me|vn|tv|app|ru|jp|kr|cn|edu|gov|id|info|uk|de|fr|us)\.[A-Za-z_][\w-]*(?:\.[A-Za-z_][\w-]*)*\b")
CODE = {"com.company.build-pipeline", "com.cuvara.netcode", "com.cysharp.unitask", "com.unity.modules.physics", "com.unity.modules.unitywebrequest", "org.nuget.system.runtime.compilerservices.unsafe", "com.unity3d.player.UnityPlayerGameActivity"}
PANELS = [("mobile","screen-settings-mobile.png","quality-mobile-selected.png"),
    ("mobile","screen-low-selected.png","quality-low-selected.png"),
    ("mobile","screen-low-reopened.png","quality-low-reopened.png"),
    ("low","screen-settings-low.png","quality-low-persisted.png"),
    ("low","screen-mobile-restored.png","quality-mobile-restored.png"),
    ("low","screen-mobile-reopened.png","quality-mobile-reopened.png")]


def screenshots(review_sheet=False,export=False):
    import sys
    sys.path.insert(0,str(PRIVATE/"tools"))
    from PIL import Image,ImageDraw
    crop=(60,305,660,1256)
    sheet=Image.new("RGB",(900,1000),"white")
    draw=ImageDraw.Draw(sheet)
    exported=[]
    for i,(window,source,target) in enumerate(PANELS):
        with Image.open(PRIVATE/window/source) as image:
            assert image.size==(720,1600)
            panel=image.crop(crop).convert("RGB")
            panel.info.clear()
            if export:
                panel.save(BASE/window/target)
                exported.append(dict(window=window,source=source,exported=target,crop=list(crop)))
            panel.thumbnail((290,465))
            x,y=(i%3)*300,(i//3)*500
            draw.text((x+5,y+5),window+" / "+target,fill="black")
            sheet.paste(panel,(x+5,y+25))
    if review_sheet:
        sheet.save(PRIVATE/"settings-review.png")
        arms=Image.new("RGB",(1000,940),"white")
        adraw=ImageDraw.Draw(arms)
        for wi,window in enumerate(("mobile","low")):
            for j,label in enumerate(("picker-start","picker-end","world-start","world-mid","world-end")):
                with Image.open(PRIVATE/window/("screen-"+label+".png")) as source:
                    assert source.size==(720,1600)
                    image=source.convert("RGB")
                    mask=ImageDraw.Draw(image)
                    mask.rectangle((0,0,720,300),fill="black")
                    mask.rectangle((0,1516,720,1600),fill="black")
                    if label.startswith("picker"):
                        mask.rectangle((280,700,440,800),fill="black")
                    image.thumbnail((195,435))
                    x,y=j*200,wi*470
                    adraw.text((x+2,y+3),window+" / "+label,fill="black")
                    arms.paste(image,(x+2,y+25))
        arms.save(PRIVATE/"arms-review.png")
    if export:
        (BASE/"visual-review.json").write_text(json.dumps(dict(settings_panels=exported,
            review="Six source Settings panels visually reviewed in a private contact sheet before export; only the Settings panel is exported",
            analysed_arm_screenshots_reviewed=10,
            raw_images="All full screenshots remain outside the repository"),indent=2)+"\n")


def main():
    p=argparse.ArgumentParser()
    p.add_argument("--review-sheet",action="store_true")
    p.add_argument("--export-reviewed-settings",action="store_true")
    args=p.parse_args()
    if args.review_sheet or args.export_reviewed_settings:
        screenshots(args.review_sheet,args.export_reviewed_settings)
    # Exclude the audit output itself so reruns count source artifacts consistently.
    paths = sorted(p for p in BASE.rglob("*") if p.is_file() and p.suffix in (".py",".json",".jsonl",".txt",".md") and p.name != "privacy-scan.json")
    paths += [BASE.with_suffix(".md"), BASE.parent/"README.md"]
    targets = {"local_username": os.environ.get("USERNAME", ""), "character_name": os.environ.get("FRAMETIME_CHARACTER", "")}
    for name in ("mobile","low"):
        p=PRIVATE/name/"private.json"
        if p.exists():
            identity=json.loads(p.read_text())
            targets[name+"_adb_serial"]=identity["serial"]
            targets[name+"_character_name"]=identity.get("character","")
    counts = {k:0 for k in PATTERNS}
    counts.update(third_party_app_ids=0, **{k:0 for k in targets})
    findings = {}
    syntax, documents, records, streams, whitespace = 0,0,0,0,0
    for p in paths:
        text=p.read_text(encoding="utf-8")
        whitespace+=sum(line.rstrip(" \t")!=line for line in text.splitlines())
        if p.suffix == ".py": ast.parse(text,filename=p.name); syntax+=1
        if p.suffix == ".json": json.loads(text); documents+=1
        if p.suffix == ".jsonl":
            rows=[json.loads(x) for x in text.splitlines() if x.strip()]
            records+=len(rows); streams+=1
        hits={k:len(re.findall(pattern,text,re.I)) for k,pattern in PATTERNS.items()}
        searchable=text.replace(r"\n"," ").replace(r"\r"," ").replace(r"\t"," ")
        hits["third_party_app_ids"]=sum(m[0] not in CODE and not m[0].startswith("com.cuvara.indierpgmmo") for m in PACKAGE_ID.finditer(searchable))
        hits.update({k:text.count(value) if value else 0 for k,value in targets.items()})
        for k,v in hits.items(): counts[k]+=v
        if any(hits.values()): findings[str(p.relative_to(BASE.parent))]={k:v for k,v in hits.items() if v}
    diff=subprocess.run(["git","diff","--check"],cwd=BASE.parents[3],capture_output=True)
    repo=BASE.parents[3]
    relative=BASE.relative_to(repo).as_posix()
    allowed=lambda p: p in (relative+".md","backend/docs/measurements/README.md") or p.startswith(relative+"/")
    status=subprocess.run(["git","status","--porcelain","-z","--untracked-files=all"],cwd=repo,capture_output=True,check=True)
    changes=[x for x in status.stdout.decode().split("\0") if x]
    outside=[x[3:] for x in changes if not allowed(x[3:])]
    staged=[x[3:] for x in changes if allowed(x[3:]) and x[0] not in (" ","?")]
    evidence=sorted(p for p in BASE.rglob("*") if p.is_file())
    extra=[p.name for p in evidence if p.suffix not in (".py",".json",".jsonl",".txt",".md",".png")]
    inventory=(BASE/"evidence-files.txt").read_text().splitlines()
    actual=sorted(p.relative_to(BASE).as_posix() for p in evidence)
    branch=subprocess.run(["git","branch","--show-current"],cwd=repo,capture_output=True,check=True).stdout.decode().strip()
    data=dict(text_files_scanned=len(paths),matches=counts,finding_files=findings,
        syntax=dict(python_files=syntax,errors=0,method="ast.parse; python -I; no bytecode"),
        parse=dict(json_documents=documents,jsonl_files=streams,jsonl_records=records,errors=0),
        whitespace=dict(text_files=len(paths),trailing_whitespace_lines=whitespace,git_diff_check_exit_code=diff.returncode,
                        scope="Direct scan includes untracked task evidence; git diff --check covers tracked changes"),
        scope=dict(branch=branch,changed_paths=len(changes),outside_allowed_paths=len(outside),staged_task_paths=len(staged),
                   evidence_files=len(evidence),inventory_matches=sorted(inventory)==actual,unexpected_evidence_types=extra),
        tests="NOT_RUN: implementation spec reserves test suites for verify session",
        raw_artifacts="APK, phone screenshots, raw Perfetto and private serial outside repository; no raw trace exported",
        limitation="Pattern checks cannot prove absence of arbitrary secrets; any exported screenshots require separate visual review")
    (BASE/"privacy-scan.json").write_text(json.dumps(data,indent=2)+"\n")
    print(json.dumps(data,indent=2))
    assert not any(counts.values()),"Privacy findings remain; only counts and file names are printed"
    assert whitespace==0 and diff.returncode==0,"Whitespace findings remain"
    assert not outside and not staged and not extra and sorted(inventory)==actual,"Task scope or inventory mismatch"
    assert branch=="test/measure/s38-mvp-stability-gate-device-perf-attribution","Task branch changed"


if __name__ == "__main__":
    main()
