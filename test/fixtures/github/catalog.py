#!/usr/bin/env python3
"""Emit a transaction to install reviewed scratch catalog fixtures via psql."""

import argparse
import json
import re
import uuid


def definition(operation, selector, deadline_ms):
    write = operation == "pull.comment"
    title = "Comment on a GitHub pull request" if write else "Read a GitHub pull request"
    description = title + " in an authorized repository."
    properties = {
        "repository": {"type": "string", "pattern": "^[A-Za-z0-9-]{1,39}/[A-Za-z0-9_.-]{1,100}$"},
        "pull_number": {"type": "integer", "minimum": 1, "maximum": 2147483647},
    }
    if write:
        properties["body"] = {"type": "string", "minLength": 1, "maxLength": 4096}
    return {
        "description": description,
        "input_schema": {"type": "object", "properties": properties, "required": sorted(properties),
                         "additionalProperties": False},
        "output_schema": {"type": "object"},
        "risk": "bounded_write" if write else "read",
        "side_effect": write,
        "retry_class": "non_retryable" if write else "safe",
        "approval": "policy",
        "open_world_result": True,
        "connector_type": "github",
        "operation": operation,
        "instance_selector": selector,
        "credential_selector": selector,
        "canonical_profile": "jcs-v1",
        "retry_qualification": "CRED-014",
        "review": {"Title": title, "Description": description, "ReviewRef": "CRED-014"},
        "resource_projection": {"fields": [
            {"name": "pull_number", "pointer": "/pull_number", "required": True, "type": "number"},
            {"name": "repository", "pointer": "/repository", "required": True, "type": "string"},
        ]},
        "limits": {"RequestBytes": 32768, "ResultBytes": 65536, "Deadline": deadline_ms * 1000000,
                   "Concurrency": 1, "MaxAttempts": 1},
        "metering": {"dimension": "calls", "units": "1", "charge_point": "result",
                     "deduplication_scope": "logical_invocation"},
    }


def literal(value):
    return "'" + value.replace("'", "''") + "'"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tenant", type=uuid.UUID, required=True)
    parser.add_argument("--selector", required=True)
    parser.add_argument("--read-version", required=True)
    parser.add_argument("--write-version")
    parser.add_argument("--read-deadline-ms", type=int, required=True)
    parser.add_argument("--write-deadline-ms", type=int, default=5000)
    args = parser.parse_args()
    if not re.fullmatch(r"[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*", args.selector):
        parser.error("invalid connector selector")
    tools = [("pull.get", args.read_version, args.read_deadline_ms)]
    if args.write_version:
        tools.append(("pull.comment", args.write_version, args.write_deadline_ms))
    for _, version, deadline in tools:
        if not re.fullmatch(r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", version) or not 1 <= deadline <= 30000:
            parser.error("expected a release version and a deadline between 1ms and 30s")

    tenant = literal(str(args.tenant))
    print("BEGIN;")
    print(f"INSERT INTO tenants (tenant_id,created_at) VALUES ({tenant}, now()) ON CONFLICT DO NOTHING;")
    for operation, version, deadline in sorted(tools):
        tool, version = literal("github." + operation), literal(version)
        document = literal(json.dumps(definition(operation, args.selector, deadline), sort_keys=True, separators=(",", ":")))
        digest = f"sha256(convert_to({document}, 'UTF8'))"
        print(f"INSERT INTO tools (tool_id,created_at) VALUES ({tool}, now()) ON CONFLICT DO NOTHING;")
        print(f"""INSERT INTO tool_versions (tool_id,version,state,definition,definition_digest,published_at)
VALUES ({tool},{version},'published',{document}::jsonb,{digest},now()) ON CONFLICT DO NOTHING;
SELECT EXISTS (SELECT 1 FROM tool_versions WHERE tool_id={tool} AND version={version}
               AND state='published' AND definition_digest={digest}) AS matches \\gset
\\if :matches
INSERT INTO tenant_tool_exposures (tenant_id,tool_id,version,enabled,updated_at)
VALUES ({tenant},{tool},{version},true,now()) ON CONFLICT DO NOTHING;
\\else
DO $$ BEGIN RAISE EXCEPTION 'Published catalog definition differs. Choose a new reviewed version.'; END $$;
\\endif""")
    print("COMMIT;")


if __name__ == "__main__":
    main()
