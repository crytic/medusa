import json
import tempfile
import unittest
from pathlib import Path

import corpus_stats as corpus


class CorpusLoaderTest(unittest.TestCase):
    def test_skips_report_objects(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            report = root / "coverage" / "revert_report.json"
            report.parent.mkdir()
            report.write_text(json.dumps({"errors": []}))
            call = {"call": {"dataAbiValues": {"methodSignature": "increment()"}}}
            (root / "seed.json").write_text(json.dumps([call]))
            self.assertEqual(corpus.load_json_files_from_subdirectory(directory), [[call]])
