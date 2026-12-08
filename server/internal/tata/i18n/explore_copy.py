"""Explore catalog copy that follows the request language."""

from explore_meta import META
from explore_questions import QUESTIONS

EXPLORE: dict[str, tuple[str, str, str]] = {}
EXPLORE.update(META)
EXPLORE.update(QUESTIONS)
