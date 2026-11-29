import base64
import hashlib
import importlib.util
import io
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
import zipfile


SCRIPT = Path(__file__).parents[1] / "check-db-mcp-pilot-plan.py"
SPEC = importlib.util.spec_from_file_location("pilot_plan", SCRIPT)
CHECK = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CHECK)


class PilotPlanTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cert = Path(temp.name) / "cert.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
                        "-subj", "/CN=Local-test", "-keyout", str(cert.with_suffix(".key")), "-out", str(cert)],
                       check=True, capture_output=True)
        cls.cert = cert.read_bytes()

    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)

    def package(self, engine, *, full=True, zip_ca=None, dataset="canonical"):
        files = CHECK.seed_files(engine, dataset)
        manifest = CHECK.manifest(files)
        self.revision = hashlib.sha256(manifest).hexdigest()
        self.dataset = dataset
        marker = f"{engine} {dataset} {self.revision}\n".encode()
        with zipfile.ZipFile(self.directory / "router.zip", "w") as archive:
            archive.writestr("bootstrap", b"router")
            archive.writestr("pilot-profile", marker)
        if full:
            ca = f"{engine}-ca.pem"
            with zipfile.ZipFile(self.directory / "executor.zip", "w") as archive:
                archive.writestr(ca, self.cert if zip_ca is None else zip_ca)
                archive.writestr("pilot-profile", marker)
            with tarfile.open(self.directory / "fixture.tar", "w:") as archive:
                for name, content in [(f"._{engine}.tar", b"AppleDouble"), (f"{engine}.tar", b"image"),
                                      ("pilot-profile", marker), ("seed-checksums", manifest),
                                      ("server-cert.pem", self.cert), (ca, self.cert),
                                      *((p.name, p.read_bytes()) for p in files)]:
                    info = tarfile.TarInfo(name)
                    info.size = len(content)
                    archive.addfile(info, io.BytesIO(content))
        files = CHECK.FULL if full else CHECK.ROUTER
        hashes = {name: CHECK.sha256(self.directory / name) for name in files}
        (self.directory / "SHA256SUMS").write_text("".join(f"{sha}  {name}\n" for name, sha in hashes.items()))
        self.hashes = hashes
        return hashes

    def verify(self, plan, engine, phase, *, minutes=60):
        return CHECK.verify(plan, self.directory, engine, phase, self.dataset, self.revision, minutes)

    def bootstrap(self, engine):
        raw = (CHECK.STACK / "hourly/seed.sh.tftpl").read_text()
        for key, value in {"engine": engine, "port": CHECK.PORTS[engine], "dataset": self.dataset,
                           "seed_revision": self.revision, "secret": "mlp-db-mcp-reader", "bucket": "fixture-bucket",
                           "version_b64": base64.b64encode(b"staged-version").decode(), "startup_minutes": 8,
                           "key": f"fixture/{self.hashes['fixture.tar']}.tar", "bundle_sha256": self.hashes["fixture.tar"]}.items():
            raw = raw.replace("$" + "{" + key + "}", str(value))
        return raw

    def plan(self, engine, hashes, phase="hourly", *, staged=True):
        changes = []

        def resource(address, after, unknown=None):
            changes.append({"mode": "managed", "address": address,
                            "change": {"actions": ["no-op"], "after": after, "after_unknown": unknown or {}}})

        def function(address, name):
            resource(address, {"filename": str(self.directory / name),
                               "source_code_hash": base64.b64encode(bytes.fromhex(hashes[name])).decode(),
                               "environment": [{"variables": {"PILOT_ENGINE": engine, "PILOT_DATASET": self.dataset,
                                                              "PILOT_SEED_REVISION": self.revision}}]})

        variables = {"pilot_dataset": {"value": self.dataset}, "pilot_seed_revision": {"value": self.revision}, "pilot_engine": {"value": engine}, "hourly": {"value": {} if phase == "hourly" else None}}
        function("aws_lambda_function.router", "router.zip")
        if staged:
            digest = hashes["fixture.tar"]
            variables["fixture_bundle"] = {"value": {"sha256": digest}}
            resource(CHECK.OBJECT, {"bucket": "fixture-bucket", "source": str(self.directory / "fixture.tar"), "source_hash": digest,
                                    "key": f"fixture/{digest}.tar", "version_id": "staged-version"})
        if phase == "hourly":
            function(CHECK.HOURLY + "aws_lambda_function.executor", "executor.zip")
            port = CHECK.PORTS[engine]
            for direction in ("ingress", "egress"):
                resource(CHECK.HOURLY + f"aws_vpc_security_group_{direction}_rule.database",
                         {"from_port": port, "to_port": port})
            resource(CHECK.HOURLY + "aws_instance.fixture", {"user_data": self.bootstrap(engine), "root_block_device": [{"volume_size": 30}]})
        outputs = {"pilot_engines": {"after": {"router": engine, "executor": engine if phase == "hourly" else None}}}
        profile = [self.dataset, self.revision]
        outputs["pilot_profiles"] = {"after": {"router": profile, "executor": profile if phase == "hourly" else None}}
        return {"variables": variables, "resource_changes": changes, "output_changes": outputs}

    def test_all_engines_with_staged_and_hourly_plans(self):
        for engine in CHECK.PORTS:
            hashes = self.package(engine)
            for phase in ("identity", "hourly"):
                with self.subTest(engine=engine, phase=phase):
                    plan = self.plan(engine, hashes, phase)
                    receipt = self.verify(plan, engine, phase)
                    self.assertEqual(receipt["sha256"], hashes)
                    self.assertEqual(receipt["target"], "pilot-" + engine)
                    self.assertTrue(receipt["fixture_staged"])
                    if phase == "hourly":
                        self.assertIn("checked in saved plan", receipt["bootstrap"])
                        self.assertEqual(receipt["database_port"], CHECK.PORTS[engine])

    def test_identity_only_router(self):
        hashes = self.package("postgres", full=False)
        plan = self.plan("postgres", hashes, "identity", staged=False)
        receipt = self.verify(plan, "postgres", "identity")
        self.assertFalse(receipt["fixture_staged"])
        with self.assertRaisesRegex(ValueError, "different phase"):
            self.verify(plan, "postgres", "hourly")

    def test_first_create_with_computed_entire_lambda_environment(self):
        hashes = self.package("postgres")
        plan = self.plan("postgres", hashes)
        for resource in plan["resource_changes"]:
            if "aws_lambda_function." in resource["address"]:
                resource["change"]["after"]["environment"] = [{}]
                resource["change"]["after_unknown"] = {"environment": [{"variables": True}]}
        with self.assertRaisesRegex(ValueError, "hourly Lambda environment"):
            self.verify(plan, "postgres", "hourly")
        identity = self.plan("postgres", hashes, "identity")
        identity["resource_changes"][0]["change"] = plan["resource_changes"][0]["change"]
        receipt = self.verify(identity, "postgres", "identity")
        self.assertIn("map pending", receipt["lambda_engine_checks"]["router"])
        del plan["output_changes"]["pilot_engines"]["after"]["executor"]
        with self.assertRaisesRegex(ValueError, "Lambda engine inputs"):
            self.verify(plan, "postgres", "hourly")

    def test_approval_is_independent_of_an_all_mysql_default(self):
        hashes = self.package("mysql")
        plan = self.plan("mysql", hashes)
        with self.assertRaisesRegex(ValueError, "saved pilot_engine"):
            self.verify(plan, "postgres", "hourly")
        with self.assertRaisesRegex(ValueError, "approved engine"):
            self.verify(plan, "", "hourly")
        del plan["variables"]["pilot_engine"]
        with self.assertRaisesRegex(ValueError, "saved pilot_engine"):
            self.verify(plan, "mysql", "hourly")

    def test_artifact_checks_detect_drift_and_mixed_ca(self):
        hashes = self.package("mysql")
        with self.assertRaisesRegex(ValueError, "seed revision differs"):
            self.verify(self.plan("postgres", hashes), "postgres", "hourly")
        (self.directory / "router.zip").write_bytes(b"different bytes")
        with self.assertRaisesRegex(ValueError, "recorded candidate hash"):
            self.verify(self.plan("mysql", hashes), "mysql", "hourly")
        hashes = self.package("mysql", zip_ca=b"another CA")
        with self.assertRaisesRegex(ValueError, "different CAs"):
            self.verify(self.plan("mysql", hashes), "mysql", "hourly")

    def test_unknown_engine_port_or_staged_version_is_rejected(self):
        hashes = self.package("mongodb")
        for address, key, bad_value in [
            ("aws_lambda_function.router", "environment", [{"variables": {}}]),
            (CHECK.HOURLY + "aws_lambda_function.executor", "environment", [{"variables": {"PILOT_ENGINE": "mysql"}}]),
            (CHECK.HOURLY + "aws_lambda_function.executor", "source_code_hash", None),
            (CHECK.OBJECT, "version_id", None),
            (CHECK.OBJECT, "key", "fixture/old.tar"),
            (CHECK.OBJECT, "source", "/different/candidate/fixture.tar"),
            (CHECK.HOURLY + "aws_vpc_security_group_ingress_rule.database", "from_port", 3306),
            (CHECK.HOURLY + "aws_vpc_security_group_egress_rule.database", "to_port", None),
        ]:
            with self.subTest(address=address, key=key):
                plan = self.plan("mongodb", hashes)
                change = next(r["change"] for r in plan["resource_changes"] if r["address"] == address)
                change["after"][key] = bad_value
                with self.assertRaises(ValueError):
                    self.verify(plan, "mongodb", "hourly")

    def test_known_bootstrap_must_load_the_approved_engine(self):
        hashes = self.package("postgres")
        plan = self.plan("postgres", hashes)
        change = plan["resource_changes"][-1]["change"]
        change["after"]["user_data"] = None
        change["after_unknown"] = {"user_data": True}
        with self.assertRaisesRegex(ValueError, "bootstrap is missing"):
            self.verify(plan, "postgres", "hourly")
        for engine in ("mysql", "postgres"):
            change["after"]["user_data"] = self.bootstrap(engine)
            if engine == "mysql":
                with self.assertRaisesRegex(ValueError, "bootstrap selects"):
                    self.verify(plan, "postgres", "hourly")
            else:
                receipt = self.verify(plan, "postgres", "hourly")
                self.assertIn("checked in saved plan", receipt["bootstrap"])

    def test_expanded_profiles_windows_and_publish_order(self):
        for engine in CHECK.PORTS:
            with self.subTest(engine=engine):
                hashes = self.package(engine, dataset="expanded")
                plan = self.plan(engine, hashes)
                self.assertEqual(self.verify(plan, engine, "hourly")["dataset"], "expanded")
                with self.assertRaisesRegex(ValueError, "certificate"):
                    self.verify(plan, engine, "hourly", minutes=3 * 24 * 60)
                with self.assertRaisesRegex(ValueError, "saved dataset"):
                    CHECK.verify(plan, self.directory, engine, "hourly", "canonical", self.revision, 60)
                with self.assertRaisesRegex(ValueError, "saved dataset"):
                    CHECK.verify(plan, self.directory, engine, "hourly", "expanded", "0" * 64, 60)
                instance = plan["resource_changes"][-1]["change"]["after"]
                instance["user_data"] = instance["user_data"].replace("bash ./prepare-dataset.sh", "true")
                with self.assertRaisesRegex(ValueError, "before publishing"):
                    self.verify(plan, engine, "hourly")

    def test_bootstrap_uses_exact_staged_object_and_hourly_limits(self):
        hashes = self.package("postgres", dataset="expanded")
        for old, new in [("fixture-bucket", "other-bucket"), ("fixture/", "other/"),
                         (base64.b64encode(b"staged-version").decode(), "YWJj"),
                         (hashes["fixture.tar"], "0" * 64), ("TimeoutStartSec=8min", "TimeoutStartSec=80min")]:
            with self.subTest(old=old):
                plan = self.plan("postgres", hashes)
                instance = plan["resource_changes"][-1]["change"]["after"]
                instance["user_data"] = instance["user_data"].replace(old, new)
                with self.assertRaises(ValueError):
                    self.verify(plan, "postgres", "hourly")
