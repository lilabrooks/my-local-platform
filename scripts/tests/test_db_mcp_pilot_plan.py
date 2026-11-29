import base64
import importlib.util
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
import zipfile


SCRIPT = Path(__file__).parents[1] / "check-db-mcp-pilot-plan.py"
SPEC = importlib.util.spec_from_file_location("pilot_plan", SCRIPT)
CHECK = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CHECK)


class PilotPlanTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)

    def package(self, engine, *, full=True, zip_ca=b"fixture CA"):
        with zipfile.ZipFile(self.directory / "router.zip", "w") as archive:
            archive.writestr("bootstrap", b"router")
        if full:
            ca = f"{engine}-ca.pem"
            with zipfile.ZipFile(self.directory / "executor.zip", "w") as archive:
                archive.writestr(ca, zip_ca)
            with tarfile.open(self.directory / "fixture.tar", "w:") as archive:
                for name, content in [(f"._{engine}.tar", b"AppleDouble"), (f"{engine}.tar", b"image"),
                                      (f"{engine}-container.sh", b"startup"),
                                      (ca, b"fixture CA")]:
                    info = tarfile.TarInfo(name)
                    info.size = len(content)
                    archive.addfile(info, io.BytesIO(content))
        files = CHECK.FULL if full else CHECK.ROUTER
        hashes = {name: CHECK.sha256(self.directory / name) for name in files}
        (self.directory / "SHA256SUMS").write_text("".join(f"{sha}  {name}\n" for name, sha in hashes.items()))
        return hashes

    def plan(self, engine, hashes, phase="hourly", *, staged=True):
        changes = []

        def resource(address, after, unknown=None):
            changes.append({"mode": "managed", "address": address,
                            "change": {"actions": ["no-op"], "after": after, "after_unknown": unknown or {}}})

        def function(address, name):
            resource(address, {"filename": str(self.directory / name),
                               "source_code_hash": base64.b64encode(bytes.fromhex(hashes[name])).decode(),
                               "environment": [{"variables": {"PILOT_ENGINE": engine}}]})

        variables = {"pilot_engine": {"value": engine}, "hourly": {"value": {} if phase == "hourly" else None}}
        function("aws_lambda_function.router", "router.zip")
        if staged:
            digest = hashes["fixture.tar"]
            variables["fixture_bundle"] = {"value": {"sha256": digest}}
            resource(CHECK.OBJECT, {"source": str(self.directory / "fixture.tar"), "source_hash": digest,
                                    "key": f"fixture/{digest}.tar", "version_id": "staged-version"})
        if phase == "hourly":
            function(CHECK.HOURLY + "aws_lambda_function.executor", "executor.zip")
            port = CHECK.PORTS[engine]
            for direction in ("ingress", "egress"):
                resource(CHECK.HOURLY + f"aws_vpc_security_group_{direction}_rule.database",
                         {"from_port": port, "to_port": port})
            resource(CHECK.HOURLY + "aws_instance.fixture", {}, {"user_data": True})
        outputs = {"pilot_engines": {"after": {"router": engine, "executor": engine if phase == "hourly" else None}}}
        return {"variables": variables, "resource_changes": changes, "output_changes": outputs}

    def test_all_engines_with_staged_and_hourly_plans(self):
        for engine in CHECK.PORTS:
            hashes = self.package(engine)
            for phase in ("identity", "hourly"):
                with self.subTest(engine=engine, phase=phase):
                    plan = self.plan(engine, hashes, phase)
                    receipt = CHECK.verify(plan, self.directory, engine, phase)
                    self.assertEqual(receipt["sha256"], hashes)
                    self.assertEqual(receipt["target"], "pilot-" + engine)
                    self.assertTrue(receipt["fixture_staged"])
                    if phase == "hourly":
                        self.assertIn("unknown in saved plan", receipt["bootstrap"])
                        self.assertEqual(receipt["database_port"], CHECK.PORTS[engine])

    def test_identity_only_router(self):
        hashes = self.package("postgres", full=False)
        plan = self.plan("postgres", hashes, "identity", staged=False)
        receipt = CHECK.verify(plan, self.directory, "postgres", "identity")
        self.assertFalse(receipt["fixture_staged"])
        with self.assertRaisesRegex(ValueError, "different phase"):
            CHECK.verify(plan, self.directory, "postgres", "hourly")

    def test_first_create_with_computed_entire_lambda_environment(self):
        hashes = self.package("postgres")
        plan = self.plan("postgres", hashes)
        for resource in plan["resource_changes"]:
            if "aws_lambda_function." in resource["address"]:
                resource["change"]["after"]["environment"] = [{}]
                resource["change"]["after_unknown"] = {"environment": [{"variables": True}]}
        receipt = CHECK.verify(plan, self.directory, "postgres", "hourly")
        self.assertIn("map pending", receipt["lambda_engine_checks"]["router"])
        self.assertIn("map pending", receipt["lambda_engine_checks"]["executor"])
        del plan["output_changes"]["pilot_engines"]["after"]["executor"]
        with self.assertRaisesRegex(ValueError, "Lambda engine inputs"):
            CHECK.verify(plan, self.directory, "postgres", "hourly")

    def test_approval_is_independent_of_an_all_mysql_default(self):
        hashes = self.package("mysql")
        plan = self.plan("mysql", hashes)
        with self.assertRaisesRegex(ValueError, "saved pilot_engine"):
            CHECK.verify(plan, self.directory, "postgres", "hourly")
        with self.assertRaisesRegex(ValueError, "approved engine"):
            CHECK.verify(plan, self.directory, "", "hourly")
        del plan["variables"]["pilot_engine"]
        with self.assertRaisesRegex(ValueError, "saved pilot_engine"):
            CHECK.verify(plan, self.directory, "mysql", "hourly")

    def test_artifact_checks_detect_drift_and_mixed_ca(self):
        hashes = self.package("mysql")
        with self.assertRaisesRegex(ValueError, "archive does not select"):
            CHECK.verify(self.plan("postgres", hashes), self.directory, "postgres", "hourly")
        (self.directory / "router.zip").write_bytes(b"different bytes")
        with self.assertRaisesRegex(ValueError, "recorded candidate hash"):
            CHECK.verify(self.plan("mysql", hashes), self.directory, "mysql", "hourly")
        hashes = self.package("mysql", zip_ca=b"another CA")
        with self.assertRaisesRegex(ValueError, "different CAs"):
            CHECK.verify(self.plan("mysql", hashes), self.directory, "mysql", "hourly")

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
                    CHECK.verify(plan, self.directory, "mongodb", "hourly")

    def test_known_bootstrap_must_load_the_approved_engine(self):
        hashes = self.package("postgres")
        plan = self.plan("postgres", hashes)
        change = plan["resource_changes"][-1]["change"]
        change["after_unknown"] = {}
        with self.assertRaisesRegex(ValueError, "bootstrap is missing"):
            CHECK.verify(plan, self.directory, "postgres", "hourly")
        template = (CHECK.STACK / "hourly/seed.sh.tftpl").read_text()
        for engine, port in [("mysql", 3306), ("postgres", 5432)]:
            change["after"]["user_data"] = template.replace("${engine}", engine).replace("${port}", str(port))
            if engine == "mysql":
                with self.assertRaisesRegex(ValueError, "bootstrap selects"):
                    CHECK.verify(plan, self.directory, "postgres", "hourly")
            else:
                receipt = CHECK.verify(plan, self.directory, "postgres", "hourly")
                self.assertIn("checked in saved plan", receipt["bootstrap"])
