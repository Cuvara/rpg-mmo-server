#!/bin/bash
# usage: run1.sh <arm> <movement> <tag>
arm=$1; mov=$2; tag=$3
id="bwi2-${tag}-${mov}-02"
cd /c/Users/duycu/AppData/Local/Temp/bwi2
RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie BENCH_TICK=1 BENCH_BW_RUN_ID=$id BENCH_BW_ARM=$arm BENCH_BW_MOVEMENT=$mov \
  dotnet test bin/GameServer.Tests.dll --filter "FullyQualifiedName~SnapshotBandwidthBench" --logger "console;verbosity=detailed" > logs/$id.log 2>&1
echo "done $id $?"
