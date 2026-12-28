"""Exercise Discord PKCE, identity confirmation and failure handling without networking."""
from base64 import urlsafe_b64encode
from hashlib import sha256
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import MagicMock, patch
from urllib.parse import parse_qs, urlencode, urlsplit

import discord_login as discord


ORIGIN = "https://friends.example.org"
APP = "123456789012345678"
IDENT = "234567890123456789"
MEMBER = "friend"
NAME = "demo_friend"


class DiscordTests(unittest.TestCase):
    def setUp(self):
        self.login = discord.DiscordLogin(ORIGIN, APP)
        self.client = self.enterContext(patch.object(discord.http.client, "HTTPSConnection"))
        self.conn = self.client.return_value
        self.tokens = dict(scope="identify", access_token="unused", refresh_token="unused", token_type="Bearer")
        self.profile = dict(id=IDENT, username=NAME)

    def begin(self, member=""):
        url, nonce = self.login.begin(member)
        self.url = urlsplit(url)
        self.params = parse_qs(self.url.query)
        return urlencode(dict(iss="https://discord.com", code="abcdef", state=self.params["state"][0])), nonce

    def responses(self, *values):
        replies = []
        for obj in values:
            response = MagicMock()
            response.status = obj if type(obj) is int else 200
            response.read.return_value = obj if type(obj) is bytes else json.dumps(obj).encode()
            replies.append(response)
        self.conn.getresponse.side_effect = replies

    def test_identity_only_pkce_and_explicit_confirm(self):
        query, nonce = self.begin(MEMBER)
        self.assertEqual((self.url.scheme, self.url.netloc, self.url.path), ("https", "discord.com", "/oauth2/authorize"))
        self.assertEqual(self.params["scope"], ["identify"])
        self.assertEqual(self.params["client_id"], [APP])
        self.assertEqual(self.params["redirect_uri"], [ORIGIN + "/discord/callback"])
        self.assertEqual(self.params["code_challenge_method"], ["S256"])
        self.assertNotIn(nonce, self.url.query)
        self.assertNotIn(MEMBER + "=", self.url.query)
        self.assertIsNone(self.login.preview(nonce))
        self.responses(self.tokens, self.profile)
        self.assertIsNone(self.login.callback(query, nonce))
        self.assertEqual([call.args for call in self.client.call_args_list], [("discord.com",)] * 2)
        exchange, lookup = self.conn.request.call_args_list
        self.assertEqual(exchange.args, ("POST", "/api/v10/oauth2/token"))
        self.assertEqual(exchange.kwargs["headers"]["Content-Type"], "application/x-www-form-urlencoded")
        form = parse_qs(exchange.kwargs["body"])
        verifier = form.pop("code_verifier")[0]
        self.assertNotIn(verifier, self.url.query)
        self.assertEqual(form, dict(code=["abcdef"], client_id=[APP],
                                  redirect_uri=self.params["redirect_uri"], grant_type=["authorization_code"]))
        challenge = urlsafe_b64encode(sha256(verifier.encode("ascii")).digest()).rstrip(b"=").decode("ascii")
        self.assertEqual(self.params["code_challenge"], [challenge])
        self.assertEqual(lookup.args, ("GET", "/api/v10/" + "users/@me"))
        self.assertEqual(lookup.kwargs["headers"]["Authorization"], "Bearer unused")
        self.assertEqual(self.conn.close.call_count, 2)
        preview = self.login.preview(nonce)
        self.assertEqual(set(preview), {"name", "link", "confirmation"})
        self.assertEqual((preview["name"], preview["link"]), (NAME, True))
        self.assertEqual(self.login.pending_id(nonce), IDENT)
        self.assertNotIn(IDENT, str(preview))
        with self.assertRaises(ValueError):
            self.login.callback(query, nonce)
        self.assertEqual(self.login.confirm(nonce, MEMBER, preview["confirmation"]), (IDENT, NAME))
        self.assertIsNone(self.login.preview(nonce))
        with self.assertRaises(ValueError):
            self.login.confirm(nonce, MEMBER, preview["confirmation"])

    def test_sign_in_cannot_become_link_or_switch_guests(self):
        for member, other in [("", MEMBER), (MEMBER, ""), (MEMBER, "someone_else"), ("", "")]:
            with self.subTest(member=member, other=other):
                self.responses(self.tokens, self.profile)
                query, nonce = self.begin(member)
                self.login.callback(query, nonce)
                preview = self.login.preview(nonce)
                self.assertEqual(preview["link"], bool(member))
                if member == other:
                    self.assertEqual(self.login.confirm(nonce, other, preview["confirmation"]), (IDENT, NAME))
                else:
                    with self.assertRaises(ValueError):
                        self.login.confirm(nonce, other, preview["confirmation"])
                self.assertIsNone(self.login.preview(nonce))

    def test_stale_confirmation_rejected(self):
        self.responses(self.tokens, self.profile, self.tokens, self.profile | dict(id=APP, username="another"))
        first, second = self.begin(), self.begin()
        self.login.callback(*first)
        self.login.callback(*second)
        with self.assertRaises(ValueError):
            self.login.confirm(second[1], "", self.login.preview(first[1])["confirmation"])

    def test_callback_requires_issuer_matched_state_and_browser(self):
        query, nonce = self.begin()
        other = self.begin()[1]
        for wrong, browser in [(query, ""), (query, other), (query + "&state=wrong", nonce),
                               (query + "&code=extra", nonce), ("broken", nonce)]:
            with self.assertRaises(ValueError):
                self.login.callback(wrong, browser)
        for change in ["&error=cancelled", "&iss=https://discord.com", "&code=", "&code=other"]:
            query, nonce = self.begin()
            with self.assertRaises(ValueError):
                self.login.callback(query + change, nonce)
            with self.assertRaises(ValueError):
                self.login.callback(query, nonce)
        for bad in ["", "https://discord.com.example.org", "https://another.example.org"]:
            query, nonce = self.begin()
            with self.assertRaises(ValueError):
                self.login.callback(query.replace("https%3A%2F%2Fdiscord.com", bad), nonce)
        self.client.assert_not_called()

    def test_ttl_includes_provider_and_confirmation_time(self):
        with patch.object(discord.time, "monotonic", return_value=1) as clock:
            first, second = self.begin(), self.begin()
            self.responses(self.tokens, self.profile)
            self.login.callback(*first)
            proof = self.login.preview(first[1])["confirmation"]
            clock.return_value += discord.LIFETIME
            self.assertIsNone(self.login.preview(first[1]))
            with self.assertRaises(ValueError):
                self.login.confirm(first[1], "", proof)
            with self.assertRaises(ValueError):
                self.login.callback(*second)
            self.assertEqual(self.client.call_count, 2)
            query, nonce = self.begin()
            def slow(*args):
                clock.return_value += discord.LIFETIME
                return IDENT, NAME
            with patch.object(discord, "_identity", side_effect=slow), self.assertRaises(ValueError):
                self.login.callback(query, nonce)
            self.assertIsNone(self.login.preview(nonce))

    def test_cancel_before_during_or_after_provider_exchange(self):
        query, nonce = self.begin()
        self.assertIsNone(self.login.pending_id(nonce))
        self.login.cancel(nonce)
        with self.assertRaises(ValueError):
            self.login.callback(query, nonce)
        query, nonce = self.begin()
        def interrupt(*args):
            with self.assertRaises(ValueError):
                self.login.callback(query, nonce)
            self.login.cancel(nonce)
            return IDENT, NAME
        with patch.object(discord, "_identity", side_effect=interrupt), self.assertRaises(ValueError):
            self.login.callback(query, nonce)
        self.assertIsNone(self.login.pending_id(nonce))
        self.client.assert_not_called()
        query, nonce = self.begin()
        self.responses(self.tokens, self.profile)
        self.login.callback(query, nonce)
        proof = self.login.preview(nonce)["confirmation"]
        self.login.cancel(nonce)
        self.assertIsNone(self.login.pending_id(nonce))
        with self.assertRaises(ValueError):
            self.login.confirm(nonce, "", proof)

    def test_failures_and_redirects_leave_no_identity(self):
        for bad in [302, 429, b"?", b" " * 65537, [], self.tokens | dict(scope="identify email"),
                    self.tokens | dict(access_token="x\r\ny"), self.tokens | dict(token_type="basic")]:
            self.responses(bad)
            query, nonce = self.begin()
            with self.assertRaisesRegex(ValueError, discord.UNAVAILABLE):
                self.login.callback(query, nonce)
            self.assertIsNone(self.login.preview(nonce))
            self.assertEqual(self.conn.request.call_count, 1)
            self.conn.reset_mock()
        for response in [307, 403, {}, dict(id=1), dict(id="0"), dict(id=str(2**64)),
                         dict(username=""), dict(username="x\n"), dict(bot=True), dict(system=True)]:
            bad = response if type(response) is int or not response else self.profile | response
            self.responses(self.tokens, bad)
            query, nonce = self.begin()
            with self.assertRaisesRegex(ValueError, discord.UNAVAILABLE):
                self.login.callback(query, nonce)
            self.assertIsNone(self.login.preview(nonce))
        self.conn.request.side_effect = TimeoutError("private")
        with self.assertRaisesRegex(ValueError, discord.UNAVAILABLE):
            self.login.callback(*self.begin())

    def test_limited_pending_attempts_and_collisions(self):
        with patch.object(discord, "MAX_FLOWS", 1):
            self.begin()
            with self.assertRaises(ValueError):
                self.begin()
        with patch.object(discord.secrets, "token_urlsafe", return_value="collision"):
            with self.assertRaises(ValueError):
                self.begin()
        self.client.assert_not_called()

    def test_no_untrusted_redirects_or_invalid_application_ids(self):
        for origin in ["http://friends.example.org", "https://localhost", "https://192.168.1.2",
                       "https://abc.lan", ORIGIN + ".local", ORIGIN + "/", ORIGIN + "?x", ORIGIN + "#",
                       ORIGIN + ":443", ORIGIN + "@wrong.example.org", ORIGIN + "\n", None]:
            with self.assertRaises(ValueError):
                discord.DiscordLogin(origin, APP)
        for app_id in ["0", str(2**64), "+2", "", "abc", 2, None]:
            with self.assertRaises(ValueError):
                discord.DiscordLogin(ORIGIN, app_id)
        self.client.assert_not_called()

    def test_private_opt_in_only(self):
        home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.object(Path, "home", return_value=home))
        load = discord.DiscordLogin.load
        self.assertIsNone(load())
        config = home / ".config/game-harbor/discord.json"
        config.parent.mkdir(mode=0o700, parents=True)
        content = dict(origin=ORIGIN, client_id=APP)
        config.write_text(json.dumps(content))
        config.chmod(0o600)
        self.assertEqual(load().origin, ORIGIN)
        for directory_mode, file_mode in [(0o755, 0o600), (0o700, 0o644)]:
            config.parent.chmod(directory_mode)
            config.chmod(file_mode)
            with self.assertRaisesRegex(ValueError, discord.CONFIG_ERROR):
                load()
        config.chmod(0o600)
        for bad in ["", "x" * 2049, "[]", json.dumps(content | dict(client_secret="no"))]:
            config.write_text(bad)
            with self.assertRaisesRegex(ValueError, discord.CONFIG_ERROR):
                load()
        source = home / "elsewhere"
        config.rename(source)
        source.write_text(json.dumps(content))
        config.symlink_to(source)
        with self.assertRaisesRegex(ValueError, discord.CONFIG_ERROR):
            load()
        self.client.assert_not_called()
