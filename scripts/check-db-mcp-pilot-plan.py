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


def seed_files(engine, dataset):
    root = STACK.parents[3]
    pilot = root / "services/db-mcp/pilot"
    seed_path = "mongo/10-meter.js" if engine == "mongodb" else f"{engine}/10-meter.sql"
    seed = root / "local/bootstrap/db-mcp" / seed_path
    files = [seed, pilot / f"{engine}-container.sh", pilot / "native-counts.sh", pilot / "prepare-dataset.sh"]
    if dataset == "expanded":
        files.append(pilot / "seed-expanded.sh")
    return files


def manifest(files):
    return "".join(f"{sha256(path)}  {path.name}\n" for path in files).encode()


def check_window(pem, minutes):
    checked = subprocess.run(["openssl", "x509", "-noout", "-checkend", str(minutes * 60)],
                             input=pem, capture_output=True)
    require(checked.returncode == 0, "certificate does not cover the approved window")


def candidate_hashes(directory, engine, dataset, revision, minutes):
    hashes = {}
    for line in (directory / "SHA256SUMS").read_text().splitlines():
        digest, sep, name = line.partition("  ")
        require(sep and name in FULL and name not in hashes, "invalid candidate SHA256SUMS")
        require(sha256(directory / name) == digest, f"{name} differs from the recorded candidate hash")
        hashes[name] = digest
    require(set(hashes) in (ROUTER, FULL), "candidate must contain the router or all three artifact hashes")
    files = seed_files(engine, dataset)
    reviewed = manifest(files)
    require(hashlib.sha256(reviewed).hexdigest() == revision, "seed revision differs from the reviewed source")
    marker = f"{engine} {dataset} {revision}\n".encode()
    for name in ("router.zip", "executor.zip"):
        if name in hashes:
            with zipfile.ZipFile(directory / name) as archive:
                require(archive.namelist().count("pilot-profile") == 1 and archive.read("pilot-profile") == marker,
                        f"{name} does not select the approved engine, dataset and seed")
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
            def content(name):
                matches = [m for m in fixture.getmembers() if m.name == name]
                require(len(matches) == 1 and matches[0].isfile(), f"missing or duplicate fixture member {name}")
                with fixture.extractfile(matches[0]) as file:
                    return file.read()

            require(content("pilot-profile") == marker and content("seed-checksums") == reviewed,
                    "fixture profile or seed manifest differs from the approval")
            for path in files:
                require(content(path.name) == path.read_bytes(), f"fixture seed file {path.name} differs from reviewed source")
            require(dataset == "expanded" or "seed-expanded.sh" not in fixture.getnames(),
                    "canonical archive includes the expanded loader")
            check_window(content(ca), minutes)
            check_window(content("server-cert.pem"), minutes)
            with fixture.extractfile(ca) as left, executor.open(ca) as right:
                require(hashlib.file_digest(left, "sha256").digest() == hashlib.file_digest(right, "sha256").digest(),
                        "executor ZIP and fixture have different CAs")
    return hashes


def verify(plan, directory, engine, phase, dataset, revision, window_minutes):
    require(engine in PORTS and phase in ("identity", "hourly"), "name an approved engine and phase")
    require(dataset in ("canonical", "expanded") and window_minutes > 0, "name the approved dataset and positive window")
    require(not plan.get("errored") and plan.get("complete") is not False, "plan is incomplete or errored")
    variables = {k: v.get("value") for k, v in plan["variables"].items()}
    require(variables.get("pilot_engine") == engine, "saved pilot_engine differs from the approved engine")
    require((variables.get("hourly") is not None) == (phase == "hourly"), "saved plan is for a different phase")
    selected = plan.get("output_changes", {}).get("pilot_engines", {}).get("after")
    require(selected == {"router": engine, "executor": engine if phase == "hourly" else None},
            "planned Lambda engine inputs are missing, unknown or differ from the approval")
    require(variables.get("pilot_dataset") == dataset and variables.get("pilot_seed_revision") == revision,
            "saved dataset or seed revision differs from the approval")
    profiles = plan.get("output_changes", {}).get("pilot_profiles", {}).get("after")
    pair = [dataset, revision]
    require(profiles == {"router": pair, "executor": pair if phase == "hourly" else None},
            "planned Lambda dataset or seed differs from the approval")
    hashes = candidate_hashes(directory, engine, dataset, revision, window_minutes)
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
            require(phase == "identity", "hourly Lambda environment must be visible after staging")
            # The first identity plan can withhold the router map until role creation.
            # pilot_engines exposes the known value from the very map assigned to this Lambda.
            unknown = resources[address].get("after_unknown", {}).get("environment") or []
            require(len(unknown) == 1 and unknown[0].get("variables") is True,
                    f"missing PILOT_ENGINE on {address}")
        else:
            require(config.get("PILOT_ENGINE") == engine and config.get("PILOT_DATASET") == dataset
                    and config.get("PILOT_SEED_REVISION") == revision, f"incorrect or unknown pilot profile on {address}")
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

    receipt = {"phase": phase, "engine": engine, "dataset": dataset, "seed_revision": revision, "window_minutes": window_minutes, "target": f"pilot-{engine}", "fixture_staged": staged,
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
    require(isinstance(user_data, str), "hourly bootstrap is missing or unknown in the saved plan")
    lines = user_data.splitlines()
    require(f"docker image load --input {engine}.tar >/dev/null" in lines and
            any(line.startswith(f'bash {engine}-container.sh "$image" mlp-db-mcp-{engine} ')
                and f":{port}:{port}'" in line for line in lines), "bootstrap selects a different engine or port")
    version = base64.b64encode(fixture["version_id"].encode()).decode()
    fetch = (f"aws s3api get-object --bucket '{fixture.get('bucket')}' --key '{fixture['key']}' "
             '--version-id "$version" fixture.tar >/dev/null')
    expected_fetch = [f"version=$(printf '%s' '{version}' | base64 -d)", fetch,
                      f"printf '%s  fixture.tar\\n' '{hashes['fixture.tar']}' | sha256sum -c -", "tar -xf fixture.tar"]
    require(fixture.get("bucket") and all(line in lines for line in expected_fetch) and
            [lines.index(line) for line in expected_fetch] == sorted(lines.index(line) for line in expected_fetch),
            "bootstrap fetch, version or digest differs from the staged fixture")
    profile_check = f"[[ $(cat pilot-profile) == '{engine} {dataset} {revision}' ]]"
    prepare = f"bash ./prepare-dataset.sh '{engine}' 'mlp-db-mcp-{engine}' '{dataset}'"
    publish = next((i for i, line in enumerate(lines) if line.startswith("aws secretsmanager put-secret-value ")), -1)
    require(profile_check in lines and prepare in lines and lines.index(profile_check) < lines.index(prepare) < publish,
            "bootstrap must verify the approved profile and native counts before publishing")
    receipt["bootstrap"] = "engine, port, profile and publish order checked in saved plan"
    hourly = variables["hourly"]
    disk = after(address).get("root_block_device") or []
    minutes = hourly.get("startup_minutes", 8)
    gib = hourly.get("volume_gib", 30)
    require(f"TimeoutStartSec={minutes}min" in lines and len(disk) == 1 and disk[0].get("volume_size") == gib,
            "rendered startup timeout or disk differs from the selected hourly configuration")
    require(window_minutes >= minutes, "approved validity window ends before the startup deadline")
    receipt["startup_minutes"] = minutes
    receipt["volume_gib"] = gib
    receipt["database_port"] = port
    receipt["fixture_version"] = fixture["version_id"]
    return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("engine", choices=PORTS, help="engine named in this run's approval")
    parser.add_argument("phase", choices=("identity", "hourly"))
    parser.add_argument("candidate", type=Path, help="private directory produced by package.sh")
    parser.add_argument("plan", type=Path, help="saved binary plan from the initialized personal pilot stack")
    parser.add_argument("--dataset", choices=("canonical", "expanded"), required=True)
    parser.add_argument("--seed-revision", required=True, help="seed manifest SHA-256 named in the approval")
    parser.add_argument("--window-minutes", type=int, required=True, help="time through the approved teardown deadline")
    args = parser.parse_args()
    try:
        plan_digest = sha256(args.plan)
        result = subprocess.run(["terraform", f"-chdir={STACK}", "show", "-json", str(args.plan.resolve())],
                                check=True, capture_output=True)
        receipt = verify(json.loads(result.stdout), args.candidate.resolve(), args.engine, args.phase,
                        args.dataset, args.seed_revision, args.window_minutes)
        require(sha256(args.plan) == plan_digest, "saved plan changed during the check")
        print(json.dumps({**receipt, "plan_sha256": plan_digest}, sort_keys=True))
    except (OSError, ValueError, KeyError, TypeError, tarfile.TarError, zipfile.BadZipFile) as error:
        sys.exit(f"Pilot plan verification failed: {error}")
    except subprocess.CalledProcessError:
        sys.exit("Terraform could not read the saved plan from the initialized personal pilot stack.")


if __name__ == "__main__":
    main()
