import contextlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch, call

import modal_setup as setup


class SetupTests(unittest.TestCase):
    def setUp(self):
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        stack.enter_context(patch.multiple(setup, ROOT=root, CONF=root / "translater.env"))
        (root / "update.conf").write_text("owner/repo\nexample.org\nmain\n")
        (root / "streams.lock").touch()
        (root / "update.lock").touch()
        self.old = "MODE=live\nOTHER=a=b\nMODAL_MONTHLY_MINUTES=90\nMODAL_ENABLE=0\nMODAL_HOST=old\n"
        setup.CONF.write_text(self.old)
        self.proxy = dict(MODAL_HOST="test--separate.eu-west.modal.run", MODAL_PROXY_KEY="key",
                          MODAL_PROXY_SECRET="test-only")
        self.restart = stack.enter_context(patch.object(setup, "restart"))
        self.run = stack.enter_context(patch.object(subprocess, "run"))
        stack.enter_context(patch.object(os, "geteuid", return_value=0, create=True))
        stack.enter_context(patch.object(setup.sys.stdin, "isatty", return_value=True))
        if os.name != "posix":
            stack.enter_context(patch.object(setup, "locked", side_effect=lambda name: contextlib.nullcontext()))

    def test_validation(self):
        self.assertEqual(setup.endpoint("https://test--separate.modal.run/"), "test--separate.modal.run")
        self.assertEqual(setup.endpoint("https://test--separate.eu-west.modal.run"), self.proxy["MODAL_HOST"])
        for bad in ["http://test.modal.run", "https://fake.org", "test.modal.run/?secret", "a@b.modal.run",
                    "test.eu-west.modal.run.evil.test", "test.us-east.modal.run",
                    "test.eu-west.modal.run/separate", "test.eu-west.modal.run:444"]:
            with self.assertRaises(setup.SetupError):
                setup.endpoint(bad)

    def test_success(self):
        self.run.return_value.returncode = 0
        with patch("builtins.input", side_effect=["ja", self.proxy["MODAL_HOST"], "ja", "ja"]), \
                patch("getpass.getpass", side_effect=["key", "test-only"]):
            setup.setup(False)
        launch, probe = self.run.call_args_list[-2:]
        self.assertIn("DynamicUser=yes", launch.args[0])
        self.assertEqual(probe.args[0], [setup.APP, "check-modal"])
        self.assertEqual(probe.kwargs["user"], "translater")
        self.assertEqual(probe.kwargs["env"]["MODAL_HOST"], self.proxy["MODAL_HOST"])
        self.assertNotIn("test-only", str(probe.args))
        self.restart.assert_called_once_with("example.org")
        text = setup.CONF.read_text()
        self.assertIn("MODAL_ENABLE=1\n", text)
        self.assertIn("MODAL_MONTHLY_MINUTES=90\n", text)
        self.assertIn("OTHER=a=b", text)
        self.assertEqual(text.count("MODAL_HOST="), 1)
        self.assertEqual(text, setup.configured(text, self.proxy))
        if os.name == "posix":
            self.assertEqual(setup.CONF.stat().st_mode & 0o777, 0o600)

    def test_probe_failure(self):
        self.run.side_effect = subprocess.CalledProcessError(1, ["check-modal"])
        with patch("builtins.input", return_value="ja"), patch.object(setup, "credentials", return_value=self.proxy):
            with self.assertRaises(subprocess.CalledProcessError):
                setup.setup(True)
        self.run.assert_called_once()
        self.restart.assert_not_called()
        self.assertEqual(setup.CONF.read_text(), self.old)

    def test_isolated_deploy_order(self):
        with patch.object(os, "geteuid", return_value=1234), patch.object(tempfile, "TemporaryDirectory") as tmp:
            tmp.return_value.__enter__.return_value = "/tmp/modal-test"
            setup.deploy()
        auth, prepare, deploy = self.run.call_args_list[-3:]
        self.assertIn("1h", auth.args[0])
        self.assertEqual(prepare.args[0][-2:], ("run", "modal_app.py::prepare"))
        self.assertEqual(deploy.args[0][-2:], ("deploy", "modal_app.py"))
        self.assertNotIn("MODAL_PROXY_SECRET", deploy.kwargs["env"])
        self.assertEqual(deploy.kwargs["cwd"], setup.SOURCE)

    def test_decline(self):
        with patch("builtins.input", side_effect=["ja", "nein"]), patch.object(setup, "credentials", return_value=self.proxy):
            setup.setup(True)
        self.restart.assert_not_called()
        self.assertEqual(setup.CONF.read_text(), self.old)

    def test_rollback(self):
        self.restart.side_effect = [setup.SetupError("offline"), None]
        with self.assertRaises(setup.SetupError):
            setup.activate(self.proxy, "example.org")
        self.assertEqual(self.restart.call_args_list, [call("example.org")] * 2)
        self.assertEqual(setup.CONF.read_text(), self.old)

    @unittest.skipUnless(os.name == "posix", "requires flock")
    def test_busy_stream(self):
        with setup.locked("streams.lock"), self.assertRaises(setup.SetupError):
            with setup.locked("streams.lock"):
                self.fail("overlapping locks")
