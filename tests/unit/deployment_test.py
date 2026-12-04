"""Public CI contract. Production workflow checks live with the deployment workflows."""

from pathlib import Path
import re
import unittest

from tests.unit.publication_test import private_prefixes

ROOT = Path(__file__).resolve().parents[2]


class PublicWorkflowTests(unittest.TestCase):
    def test_public_build_has_no_production_runner_or_credentials(self):
        workflow = ".github/workflows/ci.yml"
        if any(workflow == prefix or workflow.startswith(prefix + "/") for prefix in private_prefixes(ROOT)):
            self.skipTest("the private overlay supplies its own CI workflow")
        workflows = ROOT / ".github/workflows"
        source = (workflows / "ci.yml").read_text()
        self.assertIn("on:\n  push:\n    branches: [main]\n  pull_request:\n", source)
        self.assertIn("permissions:\n  contents: read\n", source)
        self.assertEqual(re.findall(r"(?m)^  ([a-z-]+):$", source.split("\njobs:\n", 1)[1]),
                         ["verify"])
        self.assertEqual(re.findall(r"(?m)^    runs-on: (.+)$", source), ["ubuntu-latest"])
        self.assertIn("persist-credentials: false", source)
        for text in ("secrets.", "self-hosted", "environment:", "upload-artifact", "pull_request_target"):
            self.assertNotIn(text, source)
        actions = re.findall(r"(?m)^\s+- uses: ([^\s]+)", source)
        self.assertGreater(len(actions), 0)
        for action in actions:
            self.assertRegex(action, r"^actions/[a-z-]+@[a-f0-9]{40}$")
        # A fork controls pull_request workflow YAML. The runner-access restriction
        # is external to the tree: the public repository has no self-hosted runner.
        if not (ROOT / ".private-paths").exists():
            self.assertEqual({p.name for p in workflows.iterdir() if p.suffix in {".yml", ".yaml"}},
                             {"ci.yml"})
