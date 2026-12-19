import hashlib
import importlib.util
import io
import json
from contextlib import ExitStack
import os
from pathlib import Path
import platform
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("rokadoc_setup", ROOT / "setup-rokadoc.py")
setup = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(setup)


class SetupContract(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.directory = Path(temp.name)
        self.packages = self.directory / "packages"
        self.packages.mkdir()
        self.windows = platform.system() == "Windows"
        self.executable = "rokadoc-cli.exe" if self.windows else "rokadoc-cli"
        self.destination = (self.directory / "rokadoc-cli/bin" if self.windows else self.directory / ".local/bin") / self.executable
        self.client = self.directory / "frontend"
        self.github = self.directory / "gh"
        self.marketplaces = None
        self.client_name = "copilot"
        environment = ExitStack()
        self.addCleanup(environment.close)
        environment.enter_context(patch.dict(os.environ, {"LOCALAPPDATA": str(self.directory)}))
        environment.enter_context(patch.object(Path, "home", return_value=self.directory))
        environment.enter_context(patch.object(setup.platform, "machine", return_value="x86_64"))
        environment.enter_context(patch.object(setup, "on_path", side_effect=self.command_path))
        environment.enter_context(patch.object(setup.subprocess, "check_output", side_effect=self.list_marketplaces))

    def command_path(self, name, _windows):
        if name in ("copilot", "claude", "codex"):
            self.client_name = name
        return {"claude": self.client, "copilot": self.client, "codex": self.client, "gh": self.github}.get(name)

    def list_marketplaces(self, args, **options):
        self.assertEqual(args, [self.client, "plugin", "marketplace", "list", "--json"])
        self.assertEqual(options["cwd"], ROOT)
        if self.marketplaces is not None:
            return json.dumps(self.marketplaces)
        return '{"marketplaces": []}' if self.client_name == "codex" else "[]"

    def fixture(self, directory, corrupt=False):
        archive = directory / setup.package_name(platform.system(), "x86_64")
        payload = b"fixture executable"
        if self.windows:
            with zipfile.ZipFile(archive, "w") as package:
                package.writestr(self.executable, payload)
                package.writestr("THIRD-PARTY-NOTICES.txt", "fixture license")
        else:
            with tarfile.open(archive, "w:gz") as package:
                for name, data in [(self.executable, payload), ("THIRD-PARTY-NOTICES.txt", b"fixture license")]:
                    entry = tarfile.TarInfo(name)
                    entry.size = len(data)
                    package.addfile(entry, io.BytesIO(data))
        checksum = "0" * 64 if corrupt else hashlib.sha256(archive.read_bytes()).hexdigest()
        (directory / "SHA256SUMS").write_text(f"{checksum}  {archive.name}\n", encoding="utf-8")

    def test_setup_installs_before_registering_each_supported_plugin(self):
        self.fixture(self.packages)
        for client, action in [("copilot", "install"), ("claude", "install"), ("codex", "add")]:
            with self.subTest(client=client):
                registrations = []

                def register(args, **options):
                    self.assertEqual(self.destination.read_bytes(), b"fixture executable")
                    self.assertTrue(os.access(self.destination, os.X_OK))
                    self.assertEqual(args[0], self.client)
                    self.assertEqual(options["cwd"], ROOT)
                    registrations.append(args[1:])

                with patch.object(setup.subprocess, "run", side_effect=register):
                    setup.setup(client, self.packages)
                self.assertEqual(registrations, [
                    ["plugin", "marketplace", "add", "./"],
                    ["plugin", action, "rokadoc@rokadoc-tools"],
                ])
                self.destination.unlink()

    def test_existing_cli_is_left_in_place_without_downloading(self):
        self.destination.parent.mkdir(parents=True)
        self.destination.write_bytes(b"existing executable")
        self.destination.chmod(0o755)
        with patch.object(setup.subprocess, "run") as run:
            setup.setup("codex", None)
        self.assertEqual(self.destination.read_bytes(), b"existing executable")
        self.assertEqual([call.args[0][0] for call in run.call_args_list], [self.client, self.client])

    def test_uses_release_for_missing_cli(self):
        calls = []

        def run(args, **_options):
            calls.append(args)
            if args[0] == self.github:
                self.assertEqual(args[:3], [self.github, "release", "download"])
                self.assertEqual(args[4:6], ["--repo", "github.com/yuma-shin/rokadoc-cli"])
                self.assertEqual(args[6:10], ["--pattern", setup.package_name(platform.system(), "x86_64"), "--pattern", "SHA256SUMS"])
                self.fixture(args[-1])

        with patch.object(setup.subprocess, "run", side_effect=run):
            setup.setup("copilot", None)
        self.assertEqual([call[0] for call in calls], [self.github, self.client, self.client])
        self.assertEqual(self.destination.read_bytes(), b"fixture executable")

    def test_bad_checksum_prevents_installation_and_plugin_registration(self):
        self.fixture(self.packages, corrupt=True)
        with patch.object(setup.subprocess, "run") as run:
            with self.assertRaisesRegex(ValueError, "SHA-256 checksum mismatch"):
                setup.setup("claude", self.packages)
        run.assert_not_called()
        self.assertFalse(self.destination.exists())

    def test_reuses_a_marketplace_registered_from_the_same_checkout(self):
        self.marketplaces = [{"name": "rokadoc-tools", "source": f"Local: {ROOT}"}]
        self.fixture(self.packages)
        with patch.object(setup.subprocess, "run") as run:
            setup.setup("copilot", self.packages)
        run.assert_called_once_with(
            [self.client, "plugin", "install", "rokadoc@rokadoc-tools"], cwd=ROOT, check=True,
        )

    def test_refuses_an_identically_named_marketplace_from_another_source(self):
        self.marketplaces = [{"name": "rokadoc-tools", "source": "GitHub: other/marketplace"}]
        with patch.object(setup.subprocess, "run") as run:
            with self.assertRaisesRegex(ValueError, "already registered from a different source"):
                setup.setup("copilot", self.packages)
        run.assert_not_called()
        self.assertFalse(self.destination.exists())


if __name__ == "__main__":
    unittest.main()
