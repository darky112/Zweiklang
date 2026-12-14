"""Replay the second import using only files shipped to the Modal worker."""
from pathlib import Path
import runpy
import shutil
import sys
import tempfile
import unittest
from unittest.mock import MagicMock, patch


class ModalImportTest(unittest.TestCase):
    def test_worker_import(self):
        source = Path(__file__).with_name("modal_app.py")
        sdk = MagicMock()
        image = sdk.Image.debian_slim.return_value
        for method in ("apt_install", "pip_install", "run_commands", "env", "add_local_file"):
            getattr(image, method).return_value = image
        with tempfile.TemporaryDirectory() as tmp, patch.dict(sys.modules, {"modal": sdk}):
            root = Path(tmp)
            entry = root / source.name
            shutil.copyfile(source, entry)
            local = runpy.run_path(str(source))
            for mount in image.add_local_file.call_args_list:
                src, dst = mount.args
                relative = Path(dst).relative_to("/root")
                shutil.copyfile(src, root / relative)
            worker = runpy.run_path(str(entry))
            self.assertEqual(worker["deps"], local["deps"])
            self.assertTrue(any(d.startswith("pyannote.audio") for d in worker["deps"]))
            self.assertFalse(any(d.startswith(("torch==", "torchaudio==")) for d in worker["deps"]))
