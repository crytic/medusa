import io
import tempfile
import unittest
from contextlib import redirect_stdout

import corpus_stats


class EmptyCorpusTest(unittest.TestCase):
    def test_empty_corpus(self):
        output = io.StringIO()
        with tempfile.TemporaryDirectory() as directory, redirect_stdout(output):
            corpus_stats.main(directory)
        self.assertIn("Average Length of Transactions List: 0", output.getvalue())
        self.assertIn("Number of Unique Methods: 0", output.getvalue())

    def test_missing_directory(self):
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(NotADirectoryError):
                corpus_stats.main(directory + "/missing")
