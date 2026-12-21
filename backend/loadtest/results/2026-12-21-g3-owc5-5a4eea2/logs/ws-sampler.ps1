# G3 client-host sampler: every 5 s, total CPU and per-process CPU of the players and python; every 60 s, UDP and NIC counters.
$out = '${RPG_FACTORY_WORKSPACE}\.g3c5\ev\host'
New-Item -ItemType Directory -Force -Path $out | Out-Null
$ncpu = (Get-CimInstance Win32_ComputerSystem).NumberOfLogicalProcessors
$prev = @{}; $i = 0
"ts,total_cpu_pct,proc,pid,proc_cpu_pct_of_host,ws_mib" | Out-File -Encoding ascii "$out\cpu.csv"
while ($true) {
    $ts = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ss.fffZ')
    $tot = (Get-Counter '\Processor(_Total)\% Processor Time' -SampleInterval 1 -MaxSamples 1).CounterSamples[0].CookedValue
    $now = [Diagnostics.Stopwatch]::GetTimestamp()
    $lines = @("$ts,{0:F1},_total,0,," -f $tot)
    foreach ($p in Get-Process -Name IndieRPGMMOAdventure, python, MsMpEng -ErrorAction SilentlyContinue) {
        $key = $p.Id; $cpu = $p.TotalProcessorTime.TotalSeconds
        if ($prev.ContainsKey($key)) {
            $dt = ($now - $prev[$key][1]) / [Diagnostics.Stopwatch]::Frequency
            $pct = 100.0 * ($cpu - $prev[$key][0]) / ($dt * $ncpu)
            $lines += "$ts,,$($p.Name),$($p.Id),{0:F1},{1:F0}" -f $pct, ($p.WorkingSet64 / 1MB)
        }
        $prev[$key] = @($cpu, $now)
    }
    $lines | Out-File -Append -Encoding ascii "$out\cpu.csv"
    if ($i % 12 -eq 0) {
        "== $ts" | Out-File -Append -Encoding ascii "$out\net.txt"
        (netstat -s -p udp) | Out-File -Append -Encoding ascii "$out\net.txt"
        Get-NetAdapterStatistics | Format-List Name, ReceivedDiscardedPackets, ReceivedPacketErrors, OutboundDiscardedPackets, OutboundPacketErrors, ReceivedUnicastPackets, SentUnicastPackets | Out-File -Append -Encoding ascii "$out\net.txt"
    }
    $i++
    Start-Sleep -Seconds 4
}
