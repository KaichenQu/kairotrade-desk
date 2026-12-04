"""Check tracked public files for private material before publication."""
import ipaddress
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
IDENTIFIERS_PATH = "tests/unit/private_identifiers.txt"
IPV4 = re.compile(r"(?<![\w.])(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?![\w.])")
EMAIL = re.compile(r"[\w.+%-]+@((?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,})(?![\w-])")
ABSOLUTE_HOME = re.compile(r"(?<![\w:/])/(?:Users|home)/[\w.-]+/")
HOME_DOT_PATH = re.compile(r"~/\.[\w-]+")
PUBLIC_FIXTURE_NETWORKS = tuple(map(ipaddress.IPv4Network, (
    "127.0.0.0/8", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24",
)))
# This security fixture deliberately targets the cloud metadata endpoint.
IPV4_EXCEPTIONS = {
    "internal/llm/request_security_test.go": {".".join(("169", "254", "169", "254"))},
}
EMAIL_EXCEPTIONS = {
    "web/ios/App/App/Assets.xcassets/AppIcon.appiconset/Contents.json": {"AppIcon-512" + "@2x.png"},
}

SECRET = re.compile(
    r"(?<![\w-])(?:sk-[A-Za-z0-9_-]{20,}|xai-[A-Za-z0-9_-]{20,}|"
    r"gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|"
    r"xox[abprs]-[A-Za-z0-9-]{10,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|"
    r"eyJ[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_-]*)?|"
    r"sb_(?:publishable|secret)_[A-Za-z0-9_-]{10,}|(?:sk_live_|rk_live_|whsec_)[A-Za-z0-9_]{10,}|"
    r"(?:bot)?[0-9]{6,}:[A-Za-z0-9_-]{20,})(?![\w-])"
    r"|-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----"
    r"|https?://(?:discord(?:app)?\.com/api/webhooks/[0-9]+/[\w-]+|"
    r"hooks\.slack\.com/services/[\w-]+/[\w-]+/[\w-]+)"
)
# Match the scheme and full authority so a fixture password only exempts its known URL.
URL_PASSWORD = re.compile(
    r"""\b[a-z][a-z0-9+.-]*://[^\s:/?#"'<>@`\\]*:[^\s/?#"'<>`\\]+@"""
    r"""[^\s/?#"'<>@`\\),;]+""",
    re.I,
)
# Credentials used in tests for public auth and rejection of unsafe URLs.
SECRET_FIXTURES = {
    "sb_publishable_browser_fixture_only",
    "sb_publishable_unit-public",
    "sb_publishable_valid-fallback",
    "sb_secret_never_for_browser",
}
URL_FIXTURES = {
    "https://user:dummy-secret@api.deepseek.com",
    "https://user:pass@example.com",
    "https://user:password@api.invalid",
    "https://user:password@example.invalid",
    "https://user:pw@example.com",
    "https://user:secret@api.webull.com",
    "https://user:secret@example.com",
    "https://user:secret@project.supabase.co",
    "https://username:password@auth.test.invalid",
    "postgresql://fixture:private%3Apassword@db.example:6543",
}

WORKFLOW_WORDS = (
    ("workflow secret", re.compile(r"\bsecrets\s*(?:\.|\[)", re.I)),
    ("privileged pull request event", re.compile(r"\bpull_request_target\b", re.I)),
    ("self-hosted runner", re.compile(r"(?<![\w-])self-hosted(?![\w-])", re.I)),
)
RUNS_ON = re.compile(r"""(?<![\w-])["']?runs-on["']?\s*:\s*(.*)""", re.I)
VARS_REFERENCE = re.compile(r"\bvars\s*(?:\.|\[)", re.I)
WORKFLOW_DIRECTORY = ".github/workflows/"


def problems(path, line):
    if ABSOLUTE_HOME.search(line):
        yield "absolute user path"
    if HOME_DOT_PATH.search(line):
        yield "home-relative dotfile path"
    if any(match[0] not in SECRET_FIXTURES for match in SECRET.finditer(line)):
        yield "credential-shaped string"
    if any(match[0] not in URL_FIXTURES for match in URL_PASSWORD.finditer(line)):
        yield "URL with a password"
    for match in IPV4.finditer(line):
        literal = match[0]
        try:
            address = ipaddress.IPv4Address(literal)
        except ValueError:
            continue
        if literal not in IPV4_EXCEPTIONS.get(path, ()) and not any(address in network for network in PUBLIC_FIXTURE_NETWORKS):
            yield "non-documentation IPv4 address"
    for match in EMAIL.finditer(line):
        if match[1].lower().startswith("example.") or match[0] in EMAIL_EXCEPTIONS.get(path, ()):
            continue
        # URL userinfo is checked separately.
        token_start = re.split(r'\s|["\'<>]', line[:match.start()])[-1]
        if re.search(r"://[^/?#]*$", token_start):
            continue
        yield "non-example email address"


def workflow_problems(lines):
    for index, line in enumerate(lines):
        for kind, pattern in WORKFLOW_WORDS:
            if pattern.search(line):
                yield index + 1, kind
        match = RUNS_ON.search(line)
        if not match:
            continue
        value = [match[1]]
        indent = len(line) - len(line.lstrip())
        for following in lines[index + 1:]:
            stripped = following.lstrip()
            if not stripped or stripped.startswith("#"):
                continue
            # YAML allows block sequences at the key's indentation.
            depth = len(following) - len(stripped)
            if depth < indent or (depth == indent and not stripped.startswith("- ")):
                break
            value.append(stripped)
        if any(VARS_REFERENCE.search(part) for part in value):
            yield index + 1, "variable-driven runner"


def private_prefixes(root):
    path = root / ".private-paths"
    if not path.is_file():
        return ()
    prefixes = tuple(line.strip().rstrip("/") for line in path.read_text().splitlines() if line.strip())
    if any(not name or name.startswith("/") or any(part in {"", ".", ".."} for part in name.split("/"))
           for name in prefixes):
        raise ValueError(".private-paths must contain nonempty repository-relative prefixes")
    return prefixes


def tracked_public_paths(root):
    tracked = subprocess.check_output(["git", "ls-files", "-z"], cwd=root).decode().split("\0")
    prefixes = private_prefixes(root)
    return (name for name in tracked if name and all(
        name != prefix and not name.startswith(prefix + "/") for prefix in prefixes
    ))


def protected_environment(name):
    return any(part.startswith(".env") and part != ".env.example" for part in Path(name).parts)


def read_text(root, name):
    path = root / name
    if path.is_symlink():
        return str(path.readlink())
    if not path.is_file():
        return ""
    data = path.read_bytes()
    if b"\0" in data:
        return ""
    try:
        return data.decode()
    except UnicodeDecodeError:
        return ""


def generic_findings(root, name):
    if protected_environment(name):
        yield f"{name}: tracked environment file"
        return
    lines = read_text(root, name).splitlines()
    for number, line in enumerate(lines, 1):
        for kind in problems(name, line):
            yield f"{name}:{number}: {kind}"
    if name.startswith(WORKFLOW_DIRECTORY):
        for number, kind in workflow_problems(lines):
            yield f"{name}:{number}: {kind}"


def identifier_findings(root, name, identifiers):
    if identifiers.search(name):
        yield f"{identifiers.sub('[private]', name)}: private identifier in path"
    if protected_environment(name):
        return
    for number, line in enumerate(read_text(root, name).splitlines(), 1):
        if identifiers.search(line):
            yield f"{identifiers.sub('[private]', name)}:{number}: private identifier"


class PublicationTests(unittest.TestCase):
    def test_public_tree_generic_checks(self):
        findings = [finding for name in tracked_public_paths(ROOT) for finding in generic_findings(ROOT, name)]
        self.assertFalse(findings, "\n" + "\n".join(findings))

    def test_public_tree_private_identifiers(self):
        path = ROOT / IDENTIFIERS_PATH
        if not path.is_file():
            self.skipTest("the private identifier list is absent from this checkout")
        tokens = [line.strip() for line in path.read_text().splitlines() if line.strip()]
        self.assertTrue(tokens, "the private identifier list is empty")
        identifiers = re.compile("|".join(map(re.escape, tokens)), re.I)
        findings = [finding for name in tracked_public_paths(ROOT)
                    for finding in identifier_findings(ROOT, name, identifiers)]
        self.assertFalse(findings, "\n" + "\n".join(findings))

    def test_guard_detects_planted_file_patterns(self):
        candidates = [
            ("readme.md", "/" + "Users/test/notes", "absolute user path"),
            ("readme.md", "~/" + ".operator/settings.json", "home-relative dotfile path"),
            ("readme.md", ".".join(("10", "1", "2", "3")), "non-documentation IPv4 address"),
            ("readme.md", "contributor" + "@invalid.test", "non-example email address"),
            ("readme.md", "postgresql://reader:" + "unsafe-password" + "@" + "db.example", "URL with a password"),
            ("readme.md", "postgresql://:" + "unsafe-password" + "@" + "db.example", "URL with a password"),
            ("readme.md", "redis://reader:" + "unsafe-password" + "@" + "db.example", "URL with a password"),
            ("readme.md", "https://reader:" + "p%40ss" + "@" + "www.example.com/path", "URL with a password"),
            (".env.release", "secret", "tracked environment file"),
            (WORKFLOW_DIRECTORY + "test.yml", "        token: ${{ secrets.BUILD_KEY }}", "workflow secret"),
            (WORKFLOW_DIRECTORY + "test.yml", "on: pull_request_target", "privileged pull request event"),
            (WORKFLOW_DIRECTORY + "test.yml", "    runs-on: [linux, self-hosted]", "self-hosted runner"),
            (WORKFLOW_DIRECTORY + "test.yml", "    runs-on: ${{ fromJSON(vars.RUNNER) }}", "variable-driven runner"),
            (WORKFLOW_DIRECTORY + "test.yml", '    "runs-on": >-\n      ${{ vars.RUNNER }}', "variable-driven runner"),
        ]
        secrets = (
            "sk-" + "A" * 24, "sk-ant-" + "A" * 24, "ghp_" + "A" * 24,
            "github_pat_" + "A" * 24, "xoxb-" + "A" * 24, "AKIA" + "A" * 16,
            "AIza" + "A" * 35, "eyJ" + "A" * 20 + "." + "B" * 20,
            "sb_secret_" + "A" * 24, "sb_publishable_" + "A" * 24,
            "whsec_" + "A" * 24, "sk_live_" + "A" * 24, "xai-" + "A" * 24,
            "-----BEGIN " + "OPENSSH PRIVATE KEY-----",
            "https://discord.com/api/webhooks/" + "12345678/" + "A" * 24,
            "https://hooks.slack.com/services/" + "T111/B222/" + "A" * 24,
            "bot" + "12345678:" + "A" * 24,
        )
        candidates.extend(("readme.md", value, "credential-shaped string") for value in secrets)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for number, (name, value, kind) in enumerate(candidates, 1):
                with self.subTest(case=number, kind=kind):
                    path = root / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(value + "\n")
                    self.assertTrue(any(finding.endswith(kind) for finding in generic_findings(root, name)))

    def test_generic_checks_allow_examples_and_hosted_workflows(self):
        self.assertFalse(list(problems("fixture", "192.0.2.7, 198.51.100.1, 203.0.113.2, 127.0.0.1, user@example.com")))
        self.assertFalse(list(workflow_problems([
            "on: pull_request", "jobs:", "  verify:", "    runs-on: ubuntu-latest",
            "    env:", "      FLAG: ${{ vars.BUILD_FLAG }}",
        ])))

    def test_fixture_exceptions_match_exact_values(self):
        key = "sb_publishable_unit-public"
        url = "https://user:secret@example.com"
        self.assertFalse(list(problems("fixture", f"{key} {url}")))
        self.assertIn("credential-shaped string", problems("fixture", key + "-extra"))
        self.assertIn("URL with a password", problems("fixture", url + ".invalid"))
        self.assertIn("URL with a password", problems("fixture", url + "@" + "db.example"))

    def test_identifier_search_matches_substrings_and_case(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "Readme.md").write_text("https://fixture-name-app.example.com")
            identifiers = re.compile(re.escape("FIXTURE-NAME"), re.I)
            self.assertEqual(list(identifier_findings(root, "Readme.md", identifiers)),
                             ["Readme.md:1: private identifier"])

    def test_overlay_prefixes_are_optional_and_repo_relative(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.assertEqual(private_prefixes(root), ())
            manifest = root / ".private-paths"
            manifest.write_text("private-assets/\n\ndocs/operations.md\n")
            self.assertEqual(private_prefixes(root), ("private-assets", "docs/operations.md"))
            manifest.write_text("../outside\n")
            with self.assertRaisesRegex(ValueError, "repository-relative"):
                private_prefixes(root)
