"""Synthetic negative control. Deliberately add two to the estimate."""
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from analyze import main

raise SystemExit(main(offset=2))
