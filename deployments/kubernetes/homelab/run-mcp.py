#!/usr/bin/env python3
"""Provision or retire the one-Run MCP endpoint from the trusted AR launcher."""

import argparse
import datetime as dt
import hashlib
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


NAMESPACE = "thinkpixel-tg"
NAME = "tg-demo-run"
HOST = "thinkpixeltg-mcp.thinkpixel-tg.svc.cluster.local:8443"
RELAY = "https://10.10.10.10:54466"
IMAGE = re.compile(r"quay.io/bdobrica/thinkpixeltg@sha256:[0-9a-f]{64}")
AG_URL = "https://thinkpixelag.thinkpixel-ag.svc.cluster.local:8443/v1/trusted/tools/authorize"
CURL_IMAGE = "docker.io/curlimages/curl:8.20.0@sha256:b3f1fb2a51d923260350d21b8654bbc607164a987e2f7c84a0ac199a67df812a"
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


def resources(binding, labels, image, token, use_relay):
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
    if (expiry - now).total_seconds() < 25:
        raise ValueError("Run deadline is too close to provision MCP")
    settings = {
        "tenant_id": binding["tenant_id"], "subject": binding["subject_id"],
        "agent_id": binding["agent_id"], "agent_version": version, "run_id": binding["run_id"],
        "workload_id": binding["worker_id"], "github_owner": "bdobrica",
        "github_repository": "thinkpixel-tg-demo-scratch-20261229", "github_pull_number": 1,
        "github_credential_ref": "file:/var/run/tg-github/token",
        "seam_b": {
            "endpoint": AG_URL,
            "ca_file": "/var/run/tg-seam-b/ca.crt", "client_cert_file": "/var/run/tg-seam-b/tls.crt",
            "client_key_file": "/var/run/tg-seam-b/tls.key", "policy_profile": "stable",
            "policy_version": activation,
        },
        "mcp_http": {
            "listen": ":8443", "host": HOST, "cert_file": "/var/run/tg-mcp/tls.crt",
            "key_file": "/var/run/tg-mcp/tls.key",
            "token_sha256": hashlib.sha256(token.encode("ascii")).hexdigest(),
            "expires_at": expiry.isoformat(), "read_call_id": "homelab-suite-read-01",
            "side_effect_call_id": "homelab-suite-comment-01",
        },
    }
    if use_relay:
        settings["github_egress_relay"] = {
            "endpoint": RELAY, "ca_file": "/var/run/tg-github-relay/ca.crt",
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
    if use_relay:
        policy_spec["policyTypes"].append("Egress")
        policy_spec["egress"] = [{
            "to": [{"ipBlock": {"cidr": "10.10.10.10/32"}}],
            "ports": [{"port": 54466, "protocol": "TCP"}],
        }]
    policy = {
        "apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": metadata,
        "spec": policy_spec,
    }
    template = Path(__file__).with_name("demo-run.yaml").read_text()
    pod_yaml = template.split("\n---\n")[-1].replace("TG_IMAGE", image)
    pod = json.loads(kubectl("create", "--dry-run=client", "-f", "-", "-o", "json", data=pod_yaml.encode()))
    pod["metadata"]["labels"].update(labels, **{"mcp-profile": "https"})
    pod["spec"]["activeDeadlineSeconds"] = 300
    node = kubectl("get", "pod/postgres-0", "-o", "jsonpath={.spec.nodeName}").decode().strip()
    if not re.fullmatch(r"[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?", node):
        raise ValueError("TG database node is unavailable")
    pod["spec"]["nodeSelector"] = {"kubernetes.io/hostname": node}
    gateway = pod["spec"]["containers"][0]
    pod["spec"]["initContainers"].append({
        "name": "check-ag-listener", "image": CURL_IMAGE,
        "command": ["sh", "-ec", """
            while :; do
                status=$(curl --silent --head --connect-timeout 2 --max-time 4 --cacert /var/run/tg-seam-b/ca.crt \
                    --cert /var/run/tg-seam-b/tls.crt --key /var/run/tg-seam-b/tls.key \
                    --output /dev/null --write-out '%{http_code}' "$1") || status=
                case "$status" in 404|405) exit 0;; esac
                sleep 1
            done
        """, "check-ag-listener", AG_URL],
        "securityContext": gateway["securityContext"],
        "volumeMounts": [part for part in gateway["volumeMounts"] if part["name"] == "seam-b"],
    })
    gateway["readinessProbe"] = {"tcpSocket": {"port": 8443}, "periodSeconds": 2, "timeoutSeconds": 1}
    if not use_relay:
        gateway["volumeMounts"] = [part for part in gateway["volumeMounts"] if part["name"] != "github-relay-ca"]
        pod["spec"]["volumes"] = [part for part in pod["spec"]["volumes"] if part["name"] != "github-relay-ca"]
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
    objects = resources(binding, labels, image, token, os.environ.get("TPTG_HOMELAB_RELAY") == "1")
    kubectl("create", "-f", "-", data=json.dumps(objects[0]).encode())
    try:
        for resource in objects[1:]:
            kubectl("create", "-f", "-", data=json.dumps(resource).encode())
        kubectl("wait", "--for=condition=ready", "pod/" + NAME, "--timeout=45s", timeout=55)
    except (subprocess.SubprocessError, KeyboardInterrupt):
        cleanup(labels)
        raise
    print(token)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as error:
        # Ignore child stdout/stderr. The hook's stdout is reserved for the bearer.
        raise SystemExit(f"TG MCP launcher failed ({type(error).__name__})") from None
