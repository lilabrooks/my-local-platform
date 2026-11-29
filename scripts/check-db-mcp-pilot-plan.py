#!/usr/bin/env python3
"""Check a saved personal pilot plan against the engine and files approved for this run."""

import argparse
import base64
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import zipfile


STACK = Path(__file__).resolve().parents[1] / "infra/terraform/envs/db-mcp-pilot"
PORTS = {"mysql": 3306, "postgres": 5432, "mongodb": 27017}
HOURLY = "module.hourly[0]."
OBJECT = "aws_s3_object.fixture[0]"
ROUTER = {"router.zip"}
FULL = ROUTER | {"executor.zip", "fixture.tar"}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def candidate_hashes(directory, engine):
    hashes = {}
    for line in (directory / "SHA256SUMS").read_text().splitlines():
        digest, sep, name = line.partition("  ")
        require(sep and name in FULL and name not in hashes, "invalid candidate SHA256SUMS")
        require(sha256(directory / name) == digest, f"{name} differs from the recorded candidate hash")
        hashes[name] = digest
    require(set(hashes) in (ROUTER, FULL), "candidate must contain the router or all three artifact hashes")
    if set(hashes) == FULL:
        ca = f"{engine}-ca.pem"
        with tarfile.open(directory / "fixture.tar", "r:") as fixture, zipfile.ZipFile(directory / "executor.zip") as executor:
            required = {f"{engine}.tar", f"{engine}-container.sh", ca}
            # macOS tar can also write AppleDouble files such as ._postgres.tar.
            engine_files = {name + suffix for name in PORTS for suffix in (".tar", "-container.sh", "-ca.pem")}
            members = [m for m in fixture.getmembers() if m.name in engine_files]
            require(len(members) == len(required) and {m.name for m in members if m.isfile()} == required,
                    "fixture archive does not select the approved engine")
            require([name for name in executor.namelist() if name.endswith("-ca.pem")] == [ca],
                    "executor ZIP does not select the approved engine")
            with fixture.extractfile(ca) as left, executor.open(ca) as right:
                require(hashlib.file_digest(left, "sha256").digest() == hashlib.file_digest(right, "sha256").digest(),
                        "executor ZIP and fixture have different CAs")
    return hashes


def verify(plan, directory, engine, phase):
    require(engine in PORTS and phase in ("identity", "hourly"), "name an approved engine and phase")
    require(not plan.get("errored") and plan.get("complete") is not False, "plan is incomplete or errored")
    variables = {k: v.get("value") for k, v in plan["variables"].items()}
    require(variables.get("pilot_engine") == engine, "saved pilot_engine differs from the approved engine")
    require((variables.get("hourly") is not None) == (phase == "hourly"), "saved plan is for a different phase")
    selected = plan.get("output_changes", {}).get("pilot_engines", {}).get("after")
    require(selected == {"router": engine, "executor": engine if phase == "hourly" else None},
            "planned Lambda engine inputs are missing, unknown or differ from the approval")
    hashes = candidate_hashes(directory, engine)
    resources = {r["address"]: r["change"] for r in plan["resource_changes"] if r.get("mode") == "managed"}

    def after(address):
        change = resources.get(address, {}).get("after")
        require(isinstance(change, dict), f"missing planned resource {address}")
        return change

    def check_path(value, name):
        require(isinstance(value, str) and (STACK / value).resolve() == (directory / name).resolve(),
                f"plan must use the checked candidate's {name}")

    def check_lambda(address, name):
        function = after(address)
        env = function.get("environment") or []
        require(len(env) == 1, f"missing environment on {address}")
        config = env[0].get("variables")
        if config is None:
            # With a new role ID or secret ARN, the AWS provider can withhold the whole map.
            # pilot_engines exposes the known value from the very map assigned to this Lambda.
            unknown = resources[address].get("after_unknown", {}).get("environment") or []
            require(len(unknown) == 1 and unknown[0].get("variables") is True,
                    f"missing PILOT_ENGINE on {address}")
        else:
            require(config.get("PILOT_ENGINE") == engine, f"incorrect or unknown PILOT_ENGINE on {address}")
        check_path(function.get("filename"), name)
        expected = base64.b64encode(bytes.fromhex(hashes[name])).decode()
        require(function.get("source_code_hash") == expected, f"{address} has a different {name} hash")
        return "known Terraform input; environment map pending" if config is None else "rendered environment"

    observed_environment = {"router": check_lambda("aws_lambda_function.router", "router.zip")}
    staged = variables.get("fixture_bundle") is not None
    if staged:
        require("fixture.tar" in hashes, "staging requires the complete candidate")
        fixture = after(OBJECT)
        digest = hashes["fixture.tar"]
        check_path(fixture.get("source"), "fixture.tar")
        require(variables["fixture_bundle"].get("sha256") == digest and fixture.get("source_hash") == digest
                and fixture.get("key") == f"fixture/{digest}.tar", "staged fixture hash or key differs from candidate")
    else:
        require(OBJECT not in resources and phase == "identity", "hourly proof needs the staged fixture")

    receipt = {"phase": phase, "engine": engine, "target": f"pilot-{engine}", "fixture_staged": staged,
               "lambda_engine_checks": observed_environment,
               "sha256": hashes}
    if phase == "identity":
        require(not any(address.startswith(HOURLY) for address in resources), "identity plan includes hourly resources")
        return receipt
    require(bool(fixture.get("version_id")) and resources[OBJECT]["actions"] == ["no-op"],
            "hourly plan must reuse the already staged object version")
    observed_environment["executor"] = check_lambda(HOURLY + "aws_lambda_function.executor", "executor.zip")
    port = PORTS[engine]
    for direction in ("ingress", "egress"):
        rule = after(HOURLY + f"aws_vpc_security_group_{direction}_rule.database")
        require(rule.get("from_port") == rule.get("to_port") == port,
                f"database {direction} port differs from the approved engine")
    address = HOURLY + "aws_instance.fixture"
    user_data = after(address).get("user_data")
    if user_data is None:
        # A new reader secret has a computed ARN. Terraform marks the entire template string unknown.
        require(resources[address].get("after_unknown", {}).get("user_data") is True,
                "bootstrap is missing from the plan")
        receipt["bootstrap"] = "unknown in saved plan; covered by the engine-specific mocked template tests"
    else:
        lines = user_data.splitlines()
        require(f"docker image load --input {engine}.tar >/dev/null" in lines and
                any(line.startswith(f'bash {engine}-container.sh "$image" mlp-db-mcp-{engine} ')
                    and f":{port}:{port}'" in line for line in lines), "bootstrap selects a different engine or port")
        receipt["bootstrap"] = "engine and port checked in saved plan"
    receipt["database_port"] = port
    receipt["fixture_version"] = fixture["version_id"]
    return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("engine", choices=PORTS, help="engine named in this run's approval")
    parser.add_argument("phase", choices=("identity", "hourly"))
    parser.add_argument("candidate", type=Path, help="private directory produced by package.sh")
    parser.add_argument("plan", type=Path, help="saved binary plan from the initialized personal pilot stack")
    args = parser.parse_args()
    try:
        plan_digest = sha256(args.plan)
        result = subprocess.run(["terraform", f"-chdir={STACK}", "show", "-json", str(args.plan.resolve())],
                                check=True, capture_output=True)
        receipt = verify(json.loads(result.stdout), args.candidate.resolve(), args.engine, args.phase)
        require(sha256(args.plan) == plan_digest, "saved plan changed during the check")
        print(json.dumps({**receipt, "plan_sha256": plan_digest}, sort_keys=True))
    except (OSError, ValueError, KeyError, TypeError, tarfile.TarError, zipfile.BadZipFile) as error:
        sys.exit(f"Pilot plan verification failed: {error}")
    except subprocess.CalledProcessError:
        sys.exit("Terraform could not read the saved plan from the initialized personal pilot stack.")


if __name__ == "__main__":
    main()
