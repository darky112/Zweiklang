import contextlib
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch, call

import update as u

OLD = "a" * 40
NEW = "b" * 40


class GitTest(unittest.TestCase):
    def test_fetch_and_archive_from_local_fixture(self):
        with tempfile.TemporaryDirectory() as work:
            src = Path(work) / "fixture"
            subprocess.run(["git", "init", "-q", "-b", "main", str(src)], check=True)
            (src / "example").write_text("sample")
            subprocess.run(["git", "add", "example"], cwd=src, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.org",
                            "commit", "-qm", "fixture", "--no-gpg-sign"], cwd=src, check=True)

            def local(user, args, **kwargs):
                self.assertEqual(user, u.FETCH)
                args = [src.as_uri() if arg == "git@github.com:owner/repo.git" else arg
                        for arg in args]
                return subprocess.run(args, cwd=work, check=True, **kwargs).stdout

            with patch.object(u, "run", side_effect=local):
                sha = u.fetch("owner/repo", "main")
                self.assertEqual(u.fetch("owner/repo", "main"), sha)
                archive = u.git("archive", "--format=tar", sha, stdout=subprocess.PIPE)
                self.assertIn(b"sample", archive)


class DeployTest(unittest.TestCase):
    def setUp(self):
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        stack.enter_context(patch.multiple(u, ROOT=root, CONFIG=root / "config",
                                           BIN=root / "app", BACKUPS=root / "backups",
                                           DB=root / "app.db"))
        (root / "releases").mkdir()
        u.BACKUPS.mkdir()
        u.CONFIG.write_text("owner/repo\napp.example.org\nmain\n")
        u.binary(OLD).write_bytes(b"old")
        self.installed = OLD
        for name in ("fetch", "lock", "build", "current", "switch", "service", "start"):
            setattr(self, name, stack.enter_context(patch.object(u, name)))
        self.lock.side_effect = lambda name: contextlib.nullcontext(True)
        self.fetch.return_value = NEW
        self.build.side_effect = lambda sha: u.binary(sha).write_bytes(b"new")
        self.current.side_effect = lambda: self.installed
        self.switch.side_effect = lambda sha: setattr(self, "installed", sha)

    def test_initial_install_then_no_change(self):
        self.installed = None
        u.update()
        self.assertEqual(self.installed, NEW)
        self.fetch.assert_called_once_with("owner/repo", "main")
        self.start.assert_called_once_with("app.example.org")
        u.update()
        self.build.assert_called_once_with(NEW)
        self.service.assert_called_once_with("stop")

    def test_call_during_build_defers_switch(self):
        self.lock.side_effect = [contextlib.nullcontext(True), contextlib.nullcontext(False),
                                 contextlib.nullcontext(True)]
        u.update()
        self.service.assert_not_called()
        u.update()
        self.build.assert_called_once_with(NEW)
        self.assertEqual(self.installed, NEW)

    def test_active_call_defers_build(self):
        self.lock.side_effect = [contextlib.nullcontext(False)]
        u.update()
        self.build.assert_not_called()
        self.service.assert_not_called()

    def test_build_failure_blocks_until_retry(self):
        self.build.side_effect = RuntimeError()
        with self.assertRaises(RuntimeError):
            u.update()
        u.update()
        self.build.assert_called_once()
        self.service.assert_not_called()
        self.build.side_effect = lambda sha: u.binary(sha).touch()
        u.update(retry=True)
        self.assertEqual(self.installed, NEW)

    def test_bad_health_restores_old_and_blocks(self):
        self.start.side_effect = [RuntimeError(), None]
        with self.assertRaises(RuntimeError):
            u.update()
        u.update()
        self.assertEqual(self.switch.call_args_list, [call(NEW), call(OLD)])
        self.assertEqual(self.installed, OLD)
        self.assertEqual(self.start.call_count, 2)

    def test_rollback_offline_and_no_immediate_reinstall(self):
        u.update()
        self.fetch.reset_mock()
        u.update(rollback=True)
        self.fetch.assert_not_called()
        u.update()
        self.assertEqual(self.installed, OLD)
        self.assertEqual(self.start.call_count, 2)

    def test_backup_failure_restarts_old(self):
        with patch.object(u, "backup", side_effect=OSError()), self.assertRaises(OSError):
            u.update()
        self.switch.assert_called_once_with(OLD)
        self.start.assert_called_once()

    def test_real_sqlite_snapshot_and_retention(self):
        def local(user, args, stdout):
            self.assertEqual(user, "translater")
            subprocess.run([sys.executable, *args[1:]], stdout=stdout, check=True)
        with contextlib.closing(sqlite3.connect(u.DB)) as db:
            db.execute("PRAGMA journal_mode=WAL")
            db.execute("CREATE TABLE example AS SELECT 123 AS value")
            db.commit()
            with patch.object(u, "run", side_effect=local):
                u.backup()
        with contextlib.closing(sqlite3.connect(next(u.BACKUPS.glob("*.db")))) as saved:
            self.assertEqual(saved.execute("SELECT value FROM example").fetchone(), (123,))
        for i in range(10):
            (u.BACKUPS / f"{i}.db").touch()
        u.prune({OLD})
        self.assertEqual(len(list(u.BACKUPS.glob("*.db"))), 7)
        self.assertTrue(u.binary(OLD).exists())

    def test_reject_untrusted_release_path(self):
        self.fetch.return_value = "../other"
        with self.assertRaises(ValueError):
            u.update()
        self.service.assert_not_called()


if __name__ == "__main__":
    unittest.main()
