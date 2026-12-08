"""Offline object-storage deployment contract; no Docker or cluster required."""

import json
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

import yaml

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_log_shipping as CT

DATA = CT.DEPLOY / "k8s" / "data"
RESOURCES = {"arn:aws:s3:::rpg-assets/assets/*", "arn:aws:s3:::rpg-assets/content/*"}
CHANGED_PATHS = (
    "docker-compose.yml", "docker-compose.override.yml", "k8s/data/minio.yaml",
    "k8s/data/job-minio-buckets.yaml", "k8s/data/kustomization.yaml",
    "k8s/data/secrets.example.yaml", "k8s/data/README.md", "environments.tsv",
    "docs/OBJECT-STORAGE.md", "docs/README.md", "tests/test_object_storage.py",
    "CHANGELOG.md",
)


def documents(path):
    return [doc for doc in yaml.safe_load_all(path.read_text(encoding="utf-8")) if doc]


def named(objects, kind, name):
    matches = [o for o in objects if o.get("kind") == kind and o.get("metadata", {}).get("name") == name]
    if len(matches) != 1:
        raise AssertionError(f"expected one {kind}/{name}, found {len(matches)}")
    return matches[0]


def script_text(value):
    return "\n".join(value) if isinstance(value, list) else str(value or "")


def executable_lines(script):
    return "\n".join(line for line in script.splitlines() if not line.lstrip().startswith("#"))


class ObjectStorageTests(unittest.TestCase):
    def assert_public_policy(self, policy):
        self.assertEqual(policy["Version"], "2012-10-17")
        statements = policy["Statement"]
        self.assertTrue(statements)
        resources = set()
        for statement in statements:
            self.assertTrue(set(statement) <= {"Sid", "Effect", "Principal", "Action", "Resource"})
            self.assertEqual(statement["Effect"], "Allow")
            self.assertEqual(statement["Principal"], {"AWS": ["*"]})
            self.assertEqual(statement["Action"], ["s3:GetObject"])
            self.assertTrue(set(statement["Resource"]) <= RESOURCES)
            resources.update(statement["Resource"])
        self.assertEqual(resources, RESOURCES)

    def assert_bootstrap(self, script, policy_path):
        script = executable_lines(script)
        self.assertRegex(script, r"\bmc\s+anonymous\s+set-json\s+" + re.escape(policy_path) + r"\s+")
        self.assertNotRegex(script, r"\bmc\s+anonymous\s+set\s+(?:download|public)\b")

    def test_compose_storage_and_bootstrap(self):
        services, _, volumes = CT.load_compose(False)
        server, job = services["minio"], services["minio-buckets"]
        self.assertIn("minio-data", volumes)
        self.assertIn("minio-data:/data", server["volumes"])
        self.assertTrue(server.get("healthcheck"))
        self.assertEqual(job["depends_on"]["minio"]["condition"], "service_healthy")
        self.assertEqual(str(job["restart"]), "no")
        script = script_text(job["command"])
        match = re.search(r"cat\s*>\s*(\S*public-read\.json)\s*<<\s*['\"]?(\w+)['\"]?\s*\n(.*?)\n\s*\2\s*$", script, re.M | re.S)
        self.assertIsNotNone(match, "bootstrap must write its public policy as JSON")
        self.assert_bootstrap(script, match.group(1))
        policy = match.group(3).replace("$$MINIO_BUCKET", "rpg-assets").replace("$${MINIO_BUCKET}", "rpg-assets")
        self.assert_public_policy(json.loads(policy))

    def assert_k8s_objects(self, objects):
        service = named(objects, "Service", "minio")
        stateful = named(objects, "StatefulSet", "minio")
        job = named(objects, "Job", "minio-buckets")
        config = named(objects, "ConfigMap", "minio-bucket-policy")
        self.assertEqual({p["port"] for p in service["spec"]["ports"]}, {9000, 9001})
        self.assertTrue(stateful["spec"]["volumeClaimTemplates"])
        container = named_containers(stateful)[0]
        claims = {c["metadata"]["name"] for c in stateful["spec"]["volumeClaimTemplates"]}
        self.assertTrue(any(m["name"] in claims and m["mountPath"] == "/data" for m in container["volumeMounts"]))
        self.assert_public_policy(json.loads(config["data"]["public-read.json"]))
        job_container = named_containers(job)[0]
        script = script_text(job_container.get("command")) + "\n" + script_text(job_container.get("args"))
        self.assert_bootstrap(script, "/policy/public-read.json")
        volumes = job["spec"]["template"]["spec"]["volumes"]
        policy_volume = next(v["name"] for v in volumes if v.get("configMap", {}).get("name", "").startswith("minio-bucket-policy"))
        self.assertTrue(any(m["name"] == policy_volume and m["mountPath"] == "/policy" for m in job_container["volumeMounts"]))
        for workload in (stateful, job):
            for container in named_containers(workload):
                self.assertRegex(container["image"], r"^minio/(?:minio|mc):RELEASE\.")
                self.assertNotIn(":latest", container["image"])
                for entry in container.get("env", []):
                    if entry["name"].startswith("MINIO_"):
                        ref = entry.get("valueFrom", {}).get("secretKeyRef", {})
                        self.assertEqual(ref.get("name"), "minio")
                        self.assertEqual(ref.get("key"), entry["name"])
                for source in container.get("envFrom", []):
                    self.assertEqual(source.get("secretRef", {}).get("name"), "minio")
        self.assertEqual({e["name"] for e in named_containers(stateful)[0]["env"]}, {"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"})
        credential_names = {"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD", "MINIO_UPLOAD_ACCESS_KEY", "MINIO_UPLOAD_SECRET_KEY"}
        job_env = {e["name"] for e in job_container.get("env", [])}
        self.assertTrue(credential_names <= job_env or any(
            s.get("secretRef", {}).get("name") == "minio" for s in job_container.get("envFrom", [])))
        self.assertEqual(container_image(stateful), "minio/minio:RELEASE.2025-04-22T22-12-26Z")
        self.assertEqual(container_image(job), "minio/mc:RELEASE.2025-04-16T18-13-26Z")

    def test_kustomization_and_objects(self):
        kustomization = yaml.safe_load((DATA / "kustomization.yaml").read_text(encoding="utf-8"))
        self.assertTrue({"minio.yaml", "job-minio-buckets.yaml"} <= set(kustomization["resources"]))
        self.assert_k8s_objects(documents(DATA / "minio.yaml") + documents(DATA / "job-minio-buckets.yaml"))

    @unittest.skipUnless(shutil.which("kubectl"), "kubectl is not on PATH")
    def test_kustomize_render(self):
        result = subprocess.run(["kubectl", "kustomize", str(DATA)], capture_output=True, text=True, check=True)
        self.assert_k8s_objects([doc for doc in yaml.safe_load_all(result.stdout) if doc])

    def test_example_secret_and_no_key_material(self):
        secret = named(documents(DATA / "secrets.example.yaml"), "Secret", "minio")
        values = secret["stringData"]
        self.assertEqual(set(values), {"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD", "MINIO_UPLOAD_ACCESS_KEY", "MINIO_UPLOAD_SECRET_KEY"})
        placeholders = {"minio-localdev", "localdev-minio", "rpg-assets-uploader", "localdev-uploader"}
        for value in values.values():
            self.assertTrue(value.startswith("REPLACE_ME") or value in placeholders)
        patterns = (r"\bAKIA[A-Z0-9]{16}\b", r"(?<![A-Za-z0-9+/])[A-Za-z0-9+/]{40}(?![A-Za-z0-9+/])", r"-----BEGIN [A-Z ]*(?:PRIVATE KEY|CERTIFICATE)-----")
        for relative in CHANGED_PATHS:
            path = CT.DEPLOY / relative
            self.assertTrue(path.is_file(), relative)
            contents = path.read_text(encoding="utf-8")
            for pattern in patterns:
                self.assertNotRegex(contents, pattern, relative)

    def test_compose_images_are_pinned(self):
        services, _, _ = CT.load_compose(False)
        self.assertEqual(services["minio"]["image"], "minio/minio:RELEASE.2025-04-22T22-12-26Z")
        self.assertEqual(services["minio-buckets"]["image"], "minio/mc:RELEASE.2025-04-16T18-13-26Z")

    def test_environment_ports_are_reserved_and_unique(self):
        rows = {}
        for line in CT.ENVIRONMENTS.read_text(encoding="utf-8").splitlines():
            if not line.strip() or line.startswith("#") or line.startswith("environment\t"):
                continue
            columns = line.split("\t")
            self.assertNotIn(columns[0], rows)
            rows[columns[0]] = [int(port) for port in columns[4].split(",")]
        self.assertEqual(set(rows), {"dev", "staging", "production", "test-cloud"})
        minio_ports = {
            "dev": {9400, 9401},
            "production": {9410, 9411},
            "staging": {9420, 9421},
            "test-cloud": {9430, 9431},
        }
        for name, ports in minio_ports.items():
            self.assertTrue(ports <= set(rows[name]), name)
        all_ports = [port for ports in rows.values() for port in ports]
        self.assertEqual(len(all_ports), len(set(all_ports)))


def named_containers(workload):
    return workload["spec"]["template"]["spec"]["containers"]


def container_image(workload):
    return named_containers(workload)[0]["image"]


if __name__ == "__main__":
    unittest.main()
