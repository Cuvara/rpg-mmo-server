# G3 option C: LAN-gateway ping every 1 s; writes ts,rtt_ms (or timeout). The gateway address is not written.
$out = 'C:\Workspaces\UnityIndie\.g3c3\ev\host\lan-ping.txt'
$gw = (Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Sort-Object RouteMetric | Select-Object -First 1).NextHop
"ts,rtt_ms" | Out-File -Encoding ascii $out
$p = New-Object System.Net.NetworkInformation.Ping
while ($true) {
  $ts = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ss.fffZ')
  try { $r = $p.Send($gw, 1000); if ($r.Status -eq 'Success') { $v = $r.RoundtripTime } else { $v = 'timeout' } } catch { $v = 'error' }
  "$ts,$v" | Out-File -Append -Encoding ascii $out
  $el = ((Get-Date).ToUniversalTime() - [datetime]::Parse($ts).ToUniversalTime()).TotalMilliseconds
  Start-Sleep -Milliseconds ([math]::Max(0, 1000 - $el))
}
