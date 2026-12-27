"""Build the leg-f scripted peers from a private, patched copy of backend/loadtest.

The committed loadtest seals as a harness: it verifies the join token with the
join-token secret it normally mints with. The cloud-test peers hold only what a
shipped client holds (Nakama server key, URL, pinned certificate), so the copy
is patched to seal like the shipped client: read the jti without verifying the
HMAC and REQUIRE the server's Ed25519 identity key from EnterWorldResponse. The
Nakama HTTP client is rooted on the supplied certificate; verification stays on.

Nothing in the repository is modified. The copy and binary live under SOAK_RAW;
the applied diff is written next to this script as peer-patch.diff.
"""
import difflib
import os
from pathlib import Path
import shutil
import subprocess

OUT = Path(__file__).resolve().parent
BACKEND = OUT.parents[3]
RAW = Path(os.environ["SOAK_RAW"])
BUILD = RAW / "peer-build"

PATCHES = {
    "load/player.go": [
        ("\tjoinToken string\n\tsrvAddr   string\n\tsrvTrans  string\n",
         "\tjoinToken string\n\tsrvAddr   string\n\tsrvTrans  string\n\tsrvPub    []byte // leg-f: server identity key from EnterWorldResponse\n"),
        ("\tp.srvTrans = enterResp.Transport\n",
         "\tp.srvTrans = enterResp.Transport\n\tp.srvPub = enterResp.ServerPublicKey\n"),
        ("\tclaims, err := jwt.Verify(p.joinToken, p.cfg.JoinTokenSecret)\n\tif err != nil {\n\t\treturn fmt.Errorf(\"read jti: %w\", err)\n\t}\n",
         "\t// leg-f: seal as a shipped client. It cannot verify the join token's HMAC,\n"
         "\t// so it reads the jti unverified and requires the server identity key.\n"
         "\tsecret := \"\"\n"
         "\tif len(p.srvPub) == 0 {\n\t\treturn fmt.Errorf(\"leg-f: gateway sent no server identity key\")\n\t}\n"
         "\tclaims, err := jwt.ParseUnverified(p.joinToken)\n\tif err != nil {\n\t\treturn fmt.Errorf(\"read jti: %w\", err)\n\t}\n"),
        ("sealed.ClientHandshakeConfig{JTI: claims.Jti, JoinTokenSecret: p.cfg.JoinTokenSecret},",
         "sealed.ClientHandshakeConfig{JTI: claims.Jti, JoinTokenSecret: secret, ServerPublicKey: p.srvPub},"),
    ],
    "load/auth.go": [
        ("\t\t\tTransport: &http.Transport{\n\t\t\t\tMaxIdleConns:        512,\n\t\t\t\tMaxIdleConnsPerHost: 512,\n\t\t\t},\n",
         "\t\t\tTransport: &http.Transport{\n\t\t\t\tMaxIdleConns:        512,\n\t\t\t\tMaxIdleConnsPerHost: 512,\n"
         "\t\t\t\tTLSClientConfig:     soakNakamaTLS(), // leg-f: pinned certificate as the only root\n\t\t\t},\n"),
    ],
}

EXTRA = {
    "load/soak_tls.go": '''package load

import (
\t"crypto/tls"
\t"crypto/x509"
\t"os"
)

// soakNakamaTLS roots Nakama TLS on the leg-f supplied certificate only.
func soakNakamaTLS() *tls.Config {
\tpem, err := os.ReadFile(os.Getenv("SOAK_CA_FILE"))
\tif err != nil {
\t\tpanic("leg-f: certificate file unavailable")
\t}
\troots := x509.NewCertPool()
\tif !roots.AppendCertsFromPEM(pem) {
\t\tpanic("leg-f: certificate parse failed")
\t}
\treturn &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
}
''',
}


def main():
    if BUILD.exists():
        shutil.rmtree(BUILD)
    BUILD.mkdir(parents=True)
    ignore = shutil.ignore_patterns(".git", "*.exe", "*.json", "testdata")
    shutil.copytree(BACKEND / "shared", BUILD / "shared", ignore=ignore)
    shutil.copytree(BACKEND / "loadtest", BUILD / "loadtest", ignore=ignore)
    diff = []
    for rel, edits in PATCHES.items():
        path = BUILD / "loadtest" / rel
        before = path.read_text(encoding="utf-8")
        after = before
        for old, new in edits:
            assert after.count(old) == 1, "patch anchor not unique in " + rel
            after = after.replace(old, new)
        path.write_text(after, encoding="utf-8", newline="\n")
        diff += difflib.unified_diff(before.splitlines(True), after.splitlines(True), "a/backend/loadtest/" + rel, "b/backend/loadtest/" + rel)
    for rel, text in EXTRA.items():
        (BUILD / "loadtest" / rel).write_text(text, encoding="utf-8", newline="\n")
        diff += difflib.unified_diff([], text.splitlines(True), "/dev/null", "b/backend/loadtest/" + rel)
    main_dir = BUILD / "loadtest" / "cmd" / "soakpeers"
    main_dir.mkdir(parents=True)
    shutil.copy(OUT / "peer-main.go", main_dir / "main.go")
    (OUT / "peer-patch.diff").write_text("".join(diff), encoding="utf-8", newline="\n")
    env = dict(os.environ, CGO_ENABLED="0", GOFLAGS="-mod=mod")
    for args in (["go", "vet", "./load/", "./cmd/soakpeers/"], ["go", "build", "-trimpath", "-o", str(RAW / "soak-peers.exe"), "./cmd/soakpeers/"]):
        p = subprocess.run(args, cwd=BUILD / "loadtest", env=env, capture_output=True, text=True)
        assert p.returncode == 0, args[1] + " failed:\n" + p.stderr[-2000:]
    print("patched peer copy vetted and built; diff lines:", len(diff))


if __name__ == "__main__":
    main()
