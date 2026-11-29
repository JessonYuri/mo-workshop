"""Regression tests for file-parsing edge cases."""
import json
import tempfile
import unittest
from pathlib import Path

from compose import merge_ini, sections
from seed import seed


class IniParsingTests(unittest.TestCase):
    def test_semicolons_inside_values_are_preserved(self):
        base = b'[S]\r\nX=foo;bar\r\nY=1\r\n'
        left = b'[S]\r\nX=foo;bar\r\nY=2\r\n'
        right = b'[S]\r\nX=foo;baz\r\nY=1\r\n'
        self.assertEqual(sections(base)[1][(b's', b'x')], b'foo;bar')
        self.assertEqual(sections(right)[1][(b's', b'x')], b'foo;baz')
        merged, fields = merge_ini(base, left, right, {})
        self.assertEqual(merged, b'[S]\r\nX=foo;baz\r\nY=2\r\n')
        self.assertEqual(fields, [])

    def test_only_comment_markers_after_whitespace(self):
        self.assertEqual(sections(b'[S]\r\nX=foo ; note\r\n')[1][(b's', b'x')], b'foo')
        self.assertEqual(sections(b'[S]\r\n; X=ignored\r\n')[1], {})

    def test_section_header_with_padding(self):
        base = b'[ Tank ]\r\nCost=7\r\n'
        result, fields = merge_ini(base, base, base + b'Speed=9\r\n', {})
        self.assertEqual(result, base + b'Speed=9\r\n')
        self.assertEqual(fields, [])

    def test_comment_only_divergence_is_mergeable(self):
        base = b'[S]\r\nX=1\r\n'
        result, fields = merge_ini(base, b'[S]\r\nX=1 ; left\r\n', b'[S]\r\nX=1 ; right\r\n', {})
        self.assertIsNotNone(result)
        self.assertEqual(fields, [])


class SeedEncodingTests(unittest.TestCase):
    def test_base_json_is_utf8_and_parseable(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            game, out = root / 'game', root / 'out'
            game.mkdir()
            (game / 'MentalOmegaClient.exe').write_bytes(b'client')
            (game / ('mix\u56fe.mix')).write_bytes(b'mix')
            seed(game, out)
            raw = (out / 'base.json').read_bytes()
            self.assertEqual(json.loads(raw)[0]['p'], 'mix\u56fe.mix')


if __name__ == '__main__':
    unittest.main()
