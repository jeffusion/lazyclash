"""Check the HTTP fixture without starting services or configuring TUN."""
from pathlib import Path
import runpy
import socket
from types import SimpleNamespace
import unittest


scopes = runpy.run_path(str(Path(__file__).with_name("service-scopes-e2e.py")))


class HTTPFixtureTests(unittest.TestCase):
    def request(self, authority, payload=b""):
        server = SimpleNamespace(connects=[])
        client, peer = socket.socketpair()
        with client, peer:
            client.sendall(f"CONNECT {authority} HTTP/1.1\r\n\r\n".encode() + payload)
            client.shutdown(socket.SHUT_WR)
            scopes["HTTPFixture"](peer, None, server)
            peer.shutdown(socket.SHUT_WR)
            with client.makefile("rb") as response:
                return response.read(), server.connects

    def test_https_probe_is_rejected_before_tunneling(self):
        response, connects = self.request("probe.invalid:443")
        self.assertTrue(response.startswith(b"HTTP/1.1 403 "), response)
        self.assertEqual(connects, [])

    def test_connect_alone_does_not_count_as_a_tunneled_request(self):
        response, connects = self.request("203.0.113.77:80")
        self.assertIn(b"200 Connection Established", response)
        self.assertNotIn(b"200 OK", response)
        self.assertEqual(connects, [])

    def test_http_tunnels_record_the_destination_and_request_path(self):
        for authority in ("203.0.113.77:80", "[2001:db8::77]:80", "test.invalid:80"):
            with self.subTest(authority=authority):
                response, connects = self.request(authority, b"GET /family-123 HTTP/1.1\r\n\r\n")
                self.assertIn(b"200 Connection Established\r\n\r\nHTTP/1.1 200 OK", response)
                self.assertTrue(response.endswith(b"lazyclash-scope-fixture\n"))
                self.assertEqual(connects, [(authority, "/family-123")])
