import json
import products as const

# Keep codes as strings to preserve leading zeros in Virginia ABC requests.
by_code = {code: name for name, code in const.products.items()}
if len(by_code) != len(const.products):
    raise SystemExit("Duplicate Virginia ABC product code in products.py")

print(json.dumps(by_code, indent=2))
