import pytest

from harness import launch


@pytest.fixture(scope="session")
def campaign():
    """Share one live campaign across read-only tests."""
    with launch(failing=True) as running:
        yield running
