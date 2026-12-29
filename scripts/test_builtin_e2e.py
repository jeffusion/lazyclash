"""Exercise built-in acceptance checks without changing a real launch or grant."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import signal
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("builtin_e2e", Path(__file__).with_name("builtin-e2e.py"))
builtin = importlib.util.module_from_spec(spec)
spec.loader.exec_module(builtin)


class NetworkToolTests(unittest.TestCase):
    def test_policy_inspection_uses_the_system_iproute2(self):
        for binary in ("/usr/sbin/ip", "/sbin/ip"):
            with self.subTest(binary=binary), patch.object(builtin.scopes.shutil, "which", return_value=binary) as find:
                with patch.object(builtin.scopes, "run", return_value=SimpleNamespace(stdout=b"[]")) as run:
                    builtin.scopes.assert_policy_released("-6")
                find.assert_called_with("ip", path="/usr/sbin:/sbin:/usr/bin:/bin")
                self.assertEqual([invocation.args[0] for invocation in run.call_args_list], [
                    [binary, "-j", "-6", "rule", "show"],
                    [binary, "-j", "-6", "route", "show", "table", "all"],
                ])

    def test_missing_system_iproute2_does_not_fall_back_to_path(self):
        with patch.object(builtin.scopes.shutil, "which", return_value=None), patch.object(builtin.scopes, "run") as run:
            with self.assertRaisesRegex(FileNotFoundError, "iproute2"):
                builtin.scopes.assert_policy_released("-4")
            run.assert_not_called()


class PrivateValidationTests(unittest.TestCase):
    def test_geo_repair_is_private_until_approval(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            user = SimpleNamespace(home=home, data=home / "installation")
            live = user.data / "runtime" / "geosite.dat"
            live.parent.mkdir(parents=True)
            candidate = home / ".validate-geo-test" / "data" / "GeoSite.dat"
            candidate.parent.mkdir(parents=True)
            candidate.write_bytes(b"test")
            builtin.check_private_geosite(user, b"test")
            with self.assertRaises(AssertionError):
                builtin.check_private_geosite(user, b"changed")
            for path in (live, home / "permission-pending.json", home / "apply-pending.json"):
                path.write_bytes(b"test")
                with self.assertRaises(AssertionError):
                    builtin.check_private_geosite(user, b"test")
                path.unlink()


class TrafficTests(unittest.TestCase):
    def test_repeated_http_requires_a_new_connect_and_a_new_dns_probe(self):
        host = builtin.scopes.TUN_HTTP_V4
        fixture = SimpleNamespace(connects=[(host + ":80", "/through-tun")])
        dns = object()
        with patch.object(builtin, "request") as request, patch.object(builtin.scopes, "check_tun_dns") as probe:
            with self.assertRaises(AssertionError):
                builtin.check_tun_http_dns(fixture, dns)
            probe.assert_not_called()
            request.side_effect = lambda addr, port, _: fixture.connects.append((f"{addr}:{port}", "/unrelated"))
            with self.assertRaises(AssertionError):
                builtin.check_tun_http_dns(fixture, dns)
            probe.assert_not_called()
            request.side_effect = lambda addr, port, path: fixture.connects.append((f"{addr}:{port}", path))
            builtin.check_tun_http_dns(fixture, dns)
            probe.assert_called_once_with(dns)


class GrantTests(unittest.TestCase):
    def test_reopen_uses_current_off_switch_after_overview_refresh(self):
        clicks = []
        def wait_for(title, **kwargs):
            if len(clicks) == 1:
                raise AssertionError("first click missed after redraw")
            self.assertIn(title, ("Authorize TUN", "sudo"))
        screen = SimpleNamespace(
            text=lambda: "Enter Review enabling TUN",
            setting_control=lambda *_: (10, 14 + len(clicks)))
        terminal = SimpleNamespace(screen=screen, closed=False, settle=lambda: None,
                                   click=lambda x, y: clicks.append((x, y)), wait=wait_for)
        builtin.scopes.open_tun_confirmation(terminal, user=True)
        self.assertEqual(clicks, [(10, 14), (10, 15)])

    def test_changed_generation_or_grant_after_default_cancel_prevents_approval(self):
        before = {"Generation": "previous", "TUN": False, "Capabilities": {"tun_authorized": False}}
        for change in ({"Generation": "other"}, {"Capabilities": {"tun_authorized": True}}, {"TUN": True}):
            observations = iter((before, {**before, **change}))
            instance = SimpleNamespace(root=False, status=lambda: next(observations), process=lambda: (123, 1000, 0))
            with patch.object(builtin.scopes, "check_chinese_tun_confirmation"), patch("builtins.print"):
                with self.subTest(change=change), self.assertRaises(AssertionError):
                    # No subsequent PTY is available to approve a changed instance.
                    builtin.scopes.grant_in_tui(instance, None, None)

    def test_grant_waits_for_verified_network_and_current_permission(self):
        observations = [
            {"Service": {"Active": active}, "TUN": desired, "TUNActual": actual,
             "Capabilities": {"tun_authorized": authorized}}
            for active, desired, actual, authorized in (
                (False, True, True, True), (True, False, True, True),
                (True, True, None, True), (True, True, False, True),
                (True, True, True, False), (True, True, True, True),
            )
        ]
        instance = SimpleNamespace(status=lambda: observations.pop(0))
        terminal = SimpleNamespace(wait_until=lambda *a, **kw: None,
                                   wait=lambda *a, **kw: None, wait_absent=lambda *a, **kw: None)
        with patch.object(Path, "exists", side_effect=[False] + [True] * len(observations)), \
                patch.object(builtin.scopes.time, "sleep"):
            builtin.scopes.wait_tun_grant(instance, terminal)
        self.assertFalse(observations)


class CandidateCapabilityTests(unittest.TestCase):
    def test_live_grant_loss_requires_a_test_login_running_the_approved_inode(self):
        user = SimpleNamespace(ssh=SimpleNamespace(user="fixture"), data=Path("/test"))
        digest = hashlib.sha256(b"").hexdigest()
        for uid, owner, nlink, inode, approved in (
                (0, 0, 1, 1, digest), (1001, 1001, 1, 1, digest), (1001, 0, 2, 1, digest),
                (1001, 0, 1, 2, digest), (1001, 0, 1, 1, "different")):
            fd = os.open(os.devnull, os.O_RDONLY)
            observed = SimpleNamespace(st_dev=5, st_ino=inode, st_uid=owner, st_nlink=nlink)
            live = SimpleNamespace(st_dev=5, st_ino=1)
            with self.subTest(uid=uid, owner=owner, links=nlink, inode=inode, sha=approved), \
                    patch.object(builtin.pwd, "getpwnam", return_value=SimpleNamespace(pw_uid=uid)), \
                    patch.object(os, "readlink", return_value="old"), patch.object(os, "open", return_value=fd), \
                    patch.object(os, "fstat", return_value=observed), patch.object(Path, "stat", return_value=live), \
                    patch.object(Path, "read_bytes", return_value=json.dumps({"sha256": approved}).encode()), \
                    patch.object(os, "removexattr", create=True) as remove:
                with self.assertRaises(AssertionError):
                    builtin.check_live_grant_loss(user, (321, 123))
                remove.assert_not_called()
            with self.assertRaises(OSError):
                os.fstat(fd)

    def test_only_the_approved_new_inode_may_lose_its_capability(self):
        original = SimpleNamespace(st_dev=5, st_ino=1)
        receipt = SimpleNamespace(read_bytes=lambda: b'{"sha256":"approved"}')
        for uid, links, ino, digest, capability, valid in (
                (0, 1, 1, "approved", b"admin", False),
                (1, 1, 2, "approved", b"admin", False),
                (0, 2, 2, "approved", b"admin", False),
                (0, 1, 2, "other", b"admin", False),
                (0, 1, 2, "approved", b"extra", False),
                (0, 1, 2, "approved", b"admin", True)):
            candidate = SimpleNamespace(st_dev=5, st_ino=ino, st_uid=uid, st_nlink=links)
            fd = os.open(os.devnull, os.O_RDONLY)
            with self.subTest(candidate=candidate, digest=digest, capability=capability), \
                    patch.object(os, "open", return_value=fd), \
                    patch.object(os, "fstat", return_value=candidate), \
                    patch.object(os, "getxattr", create=True, return_value=capability), \
                    patch.object(os, "removexattr", create=True) as remove:
                args = ("fixture", receipt, original, digest, b"admin")
                if valid:
                    self.assertTrue(builtin.withdraw_test_capability(*args))
                    remove.assert_called_once_with(fd, "security.capability")
                elif ino == 1:
                    self.assertFalse(builtin.withdraw_test_capability(*args))
                else:
                    with self.assertRaises(AssertionError):
                        builtin.withdraw_test_capability(*args)
                if not valid:
                    remove.assert_not_called()
            with self.assertRaises(OSError):
                os.fstat(fd)


class ActivatingCoreTests(unittest.TestCase):
    def probe(self):
        return builtin.kill_activating_core(SimpleNamespace(name="fixture"), 123, Path("/test/mihomo"))

    def test_missing_executable_and_different_program_are_retried_without_signaling(self):
        for observed in [FileNotFoundError(), ProcessLookupError(), Path("/test/other")]:
            with self.subTest(observed=observed):
                fd = os.open(os.devnull, os.O_RDONLY)
                with patch.object(os, "pidfd_open", create=True, return_value=fd), \
                        patch.object(Path, "readlink", side_effect=[observed]), \
                        patch.object(signal, "pidfd_send_signal", create=True) as send:
                    self.assertFalse(self.probe())
                    send.assert_not_called()
                with self.assertRaises(OSError):
                    os.fstat(fd)

    def test_missing_process_can_be_retried(self):
        with patch.object(os, "pidfd_open", create=True, side_effect=ProcessLookupError):
            self.assertFalse(self.probe())

    def test_pre_ready_core_is_signaled_before_a_claim_exists(self):
        fd = os.open(os.devnull, os.O_RDONLY)
        with patch.object(os, "pidfd_open", create=True, return_value=fd), \
                patch.object(Path, "readlink", return_value=Path("/test/mihomo")), \
                patch.object(Path, "glob", return_value=[]), \
                patch.object(signal, "pidfd_send_signal", create=True) as send:
            self.assertTrue(self.probe())
            self.assertEqual([c.args[1] for c in send.call_args_list], [signal.SIGSTOP, signal.SIGKILL, signal.SIGCONT])


class BuiltinGenerationTests(unittest.TestCase):
    def test_builtin_supports_shared_generation_check(self):
        instance = builtin.Instance(Path("/bin"), "fixture", Path("/tmp/fixture"))
        result = SimpleNamespace(stdout=b'{"Count":2,"SourceCopies":2,"Incomplete":0,'
                                        b'"Current":1,"History":1,"Recovery":0,"Unverified":0}')
        with patch.object(builtin, "run", return_value=result) as run:
            builtin.scopes.assert_subscription_generations(instance)
        run.assert_called_once_with(instance.command("generation-stats", fixture=True), success=True)
