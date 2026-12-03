import contextlib
import io
import json
from pathlib import Path
import signal
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import upgrade_cutover_drill as drill


class UpgradeCutoverDrillTest(unittest.TestCase):
    def test_cli_defaults_and_binary_overrides(self):
        self.assertEqual(drill.parse_args([]).scenario, "all")
        args = drill.parse_args(["--scenario", "normal", "--from-bin", "previous", "--to-bin", "next",
                                 "--keep-on-fail"])
        self.assertEqual((args.from_bin, args.to_bin), (Path("previous"), Path("next")))
        self.assertTrue(args.keep_on_fail)

    def test_cli_rejects_live_target_inputs(self):
        for flag in ("--hub-url", "--database-url", "--persona-home"):
            with self.subTest(flag=flag), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                drill.parse_args([flag, "unused"])

    def test_regressions_can_run_individually(self):
        for scenario in ("fresh-install", "legacy-backup", "plain-packages", "release-confirm-restart", "dev-confirm-restart"):
            with self.subTest(scenario=scenario):
                self.assertEqual(drill.parse_args(["--scenario", scenario]).scenario, scenario)

    def test_package_origin_counts_requests_separately_from_the_hub_feed(self):
        with tempfile.TemporaryDirectory() as directory:
            Path(directory, "latest.json").write_text("{}")
            with drill.publish(directory) as (url, server):
                for suffix, count in (("/latest.json", 0), ("/package-origin/latest.json", 0),
                                      ("/standalone-manager-origin/latest.json", 1)):
                    with drill.HTTP.open(url + suffix, timeout=3) as response:
                        self.assertEqual(json.load(response), {})
                    with server.origin_lock:
                        self.assertEqual(server.origin_requests, count)

    def test_web_cleanup_blocker_releases_detached_directory_after_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            web = Path(directory) / "web"
            child = web / "assets"
            child.mkdir(parents=True)
            child.chmod(0o750)
            (child / "index").touch()
            detached = web.with_name("web-previous")
            with self.assertRaises(drill.DrillError), drill.block_web_cleanup(child):
                self.assertEqual(stat.S_IMODE(child.stat().st_mode), 0)
                web.rename(detached)
                raise drill.DrillError("interrupted")
            self.assertEqual(stat.S_IMODE((detached / child.name).stat().st_mode), 0o750)
            self.assertTrue((detached / child.name / "index").is_file())

    def test_report_and_cleanup_on_success_failure_and_interrupt(self):
        for error in (None, drill.DrillError("failed fixture"), TimeoutError(), KeyboardInterrupt()):
            for keep in (False, True):
                with self.subTest(error=error, keep=keep), tempfile.TemporaryDirectory() as parent:
                    root = Path(parent) / "sandbox"
                    root.mkdir()
                    args = drill.parse_args(["--keep-on-fail"] if keep else [])
                    output = io.StringIO()
                    with (patch.object(drill.tempfile, "mkdtemp", return_value=str(root)),
                          patch.object(drill, "execute", side_effect=error) as execute,
                          contextlib.redirect_stdout(output)):
                        code = drill.main(args)
                    execute.assert_called_once()
                    records = output.getvalue().splitlines()
                    self.assertEqual(records[-1], "PASS" if error is None else "FAIL")
                    self.assertEqual(code, 0 if error is None else 1)
                    retained = keep and error is not None
                    self.assertEqual(root.exists(), retained)
                    if retained:
                        self.assertEqual(json.loads(records[-2])["evidence"], str(root))
                        self.assertTrue((root / "driver.log").is_file())

    def test_timed_out_command_is_reaped(self):
        with tempfile.TemporaryDirectory() as directory:
            with open(Path(directory) / "process.log", "wb") as log:
                process = subprocess.Popen([sys.executable, "-c", "import signal; signal.pause()"],
                                           stdout=log, stderr=log, start_new_session=True)
            with self.assertRaises(subprocess.TimeoutExpired):
                drill.finish_command(process, 0.05)
            self.assertEqual(process.returncode, -signal.SIGTERM)

    def test_public_status_rejects_private_material(self):
        event = {"type": "hub_update", "redacted": True, "update": {"state": "preparing"}}
        self.assertTrue(drill.public_event(event, ["synthetic-secret-marker"]))
        for value in ("synthetic-secret-marker", "check /tmp/another-path now", "postgresql://loopback/db"):
            with self.subTest(value=value):
                event["update"]["detail"] = value
                self.assertFalse(drill.public_event(event, ["synthetic-secret-marker"]))


if __name__ == "__main__":
    unittest.main()
