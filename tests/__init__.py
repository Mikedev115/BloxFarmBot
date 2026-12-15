import os
import sys

# let tests import `bloxfarmbot` from the src/ layout without installing it
sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "src"))
