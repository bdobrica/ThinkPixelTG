#!/usr/bin/env python3
"""Provision or retire the one-Run MCP endpoint from the trusted AR launcher."""

import argparse
import datetime as dt
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import stat
import subprocess
import sys
import uuid
import urllib.parse


NAMESPACE = "thinkpixel-tg"
NAME = "tg-run-gateway"
HOST = "thinkpixeltg-mcp.thinkpixel-tg.svc.cluster.local:8443"
IMAGE = re.compile(r"quay.io/bdobrica/thinkpixeltg@sha256:[0-9a-f]{64}")
AG_URL = "https://thinkpixelag.thinkpixel-ag.svc.cluster.local:8443/v1/trusted/tools/authorize"
SSH = [
    "ssh", "-F", "/dev/null", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
    "-o", "StrictHostKeyChecking=yes", "-i", str(Path.home() / ".ssh/id_k3spi"),
    "pi@10.10.10.10",
]


def kubectl(*args, data=None, timeout=30):
    command = shlex.join(["sudo", "kubectl", "-n", NAMESPACE, *args])
    return subprocess.run(
        [*SSH, command], input=data, capture_output=True, check=True, timeout=timeout,
    ).stdout


def labels_for(binding):
    keys = ("run_id", "attempt_id")
    for key in keys:
        if str(uuid.UUID(binding[key])) != binding[key]:
            raise ValueError(f"{key} must be a canonical UUID")
    return {"thinkpixel.io/run": binding["run_id"], "thinkpixel.io/attempt": binding["attempt_id"]}


def cleanup(labels):
    selector = ",".join(f"{key}={value}" for key, value in labels.items())
    kubectl("delete", "pod,configmap,networkpolicy", "-l", selector,
            "--ignore-not-found", "--timeout=40s", timeout=48)


def live_policy_version(binding):
    admit_version = str(binding["policy_version"])
    override_path = os.environ.get("TPTG_HOMELAB_POLICY_FILE")
    if not override_path:
        return admit_version
    try:
        descriptor = os.open(override_path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return admit_version
    with os.fdopen(descriptor, "rb") as override:
        metadata = os.fstat(override.fileno())
        if not stat.S_ISREG(metadata.st_mode) or metadata.st_uid != os.geteuid() or metadata.st_mode & 0o077:
            raise ValueError("live policy override must be a private operator file")
        document = json.loads(override.read(1025))
    if set(document) != {"run_id", "policy_version"} or str(uuid.UUID(document["run_id"])) != document["run_id"]:
        raise ValueError("invalid Run-specific live policy override")
    if document["run_id"] != binding["run_id"]:
        return admit_version
    version = str(document["policy_version"])
    if not re.fullmatch(r"[1-9][0-9]{0,18}", version) or int(version) <= int(admit_version):
        raise ValueError("expected a newer live policy version for the matched Run")
    return version


def resources(binding, labels, image, token, fixture):
    for key in ("tenant_id", "subject_id", "agent_id", "worker_id"):
        if str(uuid.UUID(binding[key])) != binding[key]:
            raise ValueError(f"{key} must be a canonical UUID")
    version = binding["version_digest"]
    activation = live_policy_version(binding)
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", version) or not re.fullmatch(r"[1-9][0-9]{0,18}", activation):
        raise ValueError("invalid agent version or policy activation")
    deadline = dt.datetime.fromisoformat(binding["deadline_at"])
    if deadline.tzinfo is None:
        raise ValueError("deadline_at must include a timezone")
    now = dt.datetime.now(dt.timezone.utc)
    expiry = min(deadline, now + dt.timedelta(minutes=4, seconds=55))
    if expiry <= now:
        raise ValueError("Run deadline has passed")
    settings = {
        **fixture.get("runtime", {}),
        "http": {"address": ":8443", **fixture.get("runtime", {}).get("http", {})},
        "run_gateway": {
            "tenant_id": binding["tenant_id"], "subject": binding["subject_id"],
            "agent_id": binding["agent_id"], "agent_version": version, "run_id": binding["run_id"],
            "workload_id": binding["worker_id"], "tools": fixture["tools"],
            "github": {
                **fixture["github"],
                "ca_file": "/var/run/tg-github-relay/ca.crt",
                "projected_token_path": "/var/run/tg-github/token",
                "allow_private_address": True,
            },
            "seam_b": {
                "endpoint": AG_URL,
                "ca_file": "/var/run/tg-seam-b/ca.crt", "client_cert_file": "/var/run/tg-seam-b/tls.crt",
                "client_key_file": "/var/run/tg-seam-b/tls.key", "policy_profile": "stable",
                "policy_version": activation,
            },
            "access": {
                "host": HOST, "cert_file": "/var/run/tg-mcp/tls.crt", "key_file": "/var/run/tg-mcp/tls.key",
                "token_sha256": hashlib.sha256(token.encode("ascii")).hexdigest(),
                "expires_at": expiry.isoformat(), "read_call_id": fixture["read_call_id"],
                "side_effect_call_id": fixture.get("side_effect_call_id", ""),
            },
        },
    }
    metadata = {"name": NAME, "namespace": NAMESPACE, "labels": labels}
    config = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": metadata,
              "data": {"config.json": json.dumps(settings)}}
    policy_spec = {
        "podSelector": {"matchLabels": labels}, "policyTypes": ["Ingress"],
        "ingress": [{
            "from": [{
                "namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": "thinkpixel-ar-m1"}},
                "podSelector": {"matchLabels": {"thinkpixel.io/attempt": binding["attempt_id"]}},
            }],
            "ports": [{"port": 8443, "protocol": "TCP"}],
        }],
    }
    relay = urllib.parse.urlsplit(fixture["github"]["endpoint"])
    address = ipaddress.IPv4Address(relay.hostname)
    if relay.scheme != "https" or not address.is_private or relay.port is None:
        raise ValueError("fixture relay must specify a private HTTPS address and port")
    policy_spec["policyTypes"].append("Egress")
    policy_spec["egress"] = [{
        "to": [{"ipBlock": {"cidr": f"{address}/32"}}],
        "ports": [{"port": relay.port, "protocol": "TCP"}],
    }]
    policy = {
        "apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": metadata,
        "spec": policy_spec,
    }
    template = Path(__file__).with_name("run-gateway.yaml").read_text()
    pod_yaml = template.split("\n---\n")[-1].replace("TG_IMAGE", image)
    pod = json.loads(kubectl("create", "--dry-run=client", "-f", "-", "-o", "json", data=pod_yaml.encode()))
    pod["metadata"]["labels"].update(labels)
    pod["spec"]["activeDeadlineSeconds"] = max(1, int((expiry - now).total_seconds()))
    for volume in pod["spec"]["volumes"]:
        if volume["name"] == "github":
            volume["projected"]["sources"][0]["serviceAccountToken"]["audience"] = str(address)
    node = kubectl("get", "pod/postgres-0", "-o", "jsonpath={.spec.nodeName}").decode().strip()
    if not re.fullmatch(r"[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?", node):
        raise ValueError("TG database node is unavailable")
    pod["spec"]["nodeSelector"] = {"kubernetes.io/hostname": node}
    return config, policy, pod


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cleanup", action="store_true")
    options = parser.parse_args()
    binding = json.loads(sys.stdin.buffer.read(8193))
    labels = labels_for(binding)
    if options.cleanup:
        cleanup(labels)
        return
    image = os.environ.get("TPTG_HOMELAB_IMAGE", "")
    if not IMAGE.fullmatch(image):
        raise ValueError("TPTG_HOMELAB_IMAGE must pin the published TG digest")
    token = secrets.token_urlsafe(32)
    fixture_path = Path(os.environ["TPTG_HOMELAB_FIXTURE"])
    with fixture_path.open("rb") as stream:
        fixture = json.loads(stream.read(65537))
    objects = resources(binding, labels, image, token, fixture)
    kubectl("create", "-f", "-", data=json.dumps(objects[0]).encode())
    try:
        for resource in objects[1:]:
            kubectl("create", "-f", "-", data=json.dumps(resource).encode())
        requested = fixture.get("provision_timeout_seconds", 45)
        if type(requested) is not int or requested < 1:
            raise ValueError("invalid provision timeout")
        remaining = int((dt.datetime.fromisoformat(binding["deadline_at"]) - dt.datetime.now(dt.timezone.utc)).total_seconds())
        if remaining < 1:
            raise ValueError("Run expired during provisioning")
        budget = min(requested, remaining)
        kubectl("wait", "--for=condition=ready", "pod/" + NAME, f"--timeout={budget}s", timeout=min(budget + 5, remaining))
    except (subprocess.SubprocessError, ValueError, KeyboardInterrupt):
        cleanup(labels)
        raise
    print(token)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as error:
        # Ignore child stdout/stderr. The hook's stdout is reserved for the bearer.
        raise SystemExit(f"TG MCP launcher failed ({type(error).__name__})") from None
