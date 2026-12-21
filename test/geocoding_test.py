"""Offline checks for Wake County coordinate updates."""
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
SCRIPTS = ROOT / 'scripts'


class GeocodingTest(unittest.TestCase):
    def test_address_matches_inventory_format(self):
        parser = runpy.run_path(SCRIPTS / 'scrape-wake-addresses.py')['AddressParser']()
        parser.feed('<span class="address">7200 Sandy Fork Rd.<br/>Raleigh, NC 27609</span>')
        self.assertEqual(parser.addresses, {'7200 Sandy Fork Rd. Raleigh, NC 27609'})

    def test_partial_sample_preserves_unsampled_stores(self):
        script = SCRIPTS / 'geocode-wake-stores.py'
        module = runpy.run_path(script)
        cached = module['load_existing_coords'](ROOT / 'pkg/nc/wake/stores.go')
        self.assertGreater(len(cached), 1)
        with tempfile.TemporaryDirectory() as tmp:
            sample, output = Path(tmp) / 'sample.json', Path(tmp) / 'out.json'
            sample.write_text(json.dumps([next(iter(cached))]))
            with patch('sys.argv', [str(script), str(sample), str(output)]), \
                    patch('urllib.request.urlopen', side_effect=AssertionError('unexpected network request')):
                module['main']()
            self.assertEqual(json.loads(output.read_text()), cached)


if __name__ == '__main__':
    unittest.main()
