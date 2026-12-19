"""The example app of Polder: one web page that makes two calls to the outside.

The app reaches the outside only through its egress proxy, which HTTPS_PROXY names.
Its contract, polder.contract.json, declares the first host and not the second.
The page says what happened to each call.
"""

import os
import signal
import sys
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from types import FrameType

PORT = 8080
DECLARED_HOST = "api.github.com"
UNDECLARED_HOST = "example.com"


def call(host: str) -> str:
    """Makes one HTTPS call to host and returns a sentence that says what happened."""
    try:
        # urllib reads HTTPS_PROXY by itself and sends the call through that proxy.
        with urllib.request.urlopen(f"https://{host}/", timeout=10) as response:
            return f"The call passed. {host} answered with status {response.status}."
    except urllib.error.HTTPError as error:
        # The host answered with an error status. The call still reached it.
        return f"The call passed. {host} answered with status {error.code}."
    except urllib.error.URLError as error:
        # Nothing came back from the host. When the egress proxy refuses a call, the
        # reason holds the egress proxy's answer.
        return f"The call did not pass. {error.reason}."
    except TimeoutError:
        return f"The call did not pass. {host} did not answer in time."
    except OSError as error:
        # The connection broke after the call was sent, for example because the egress
        # proxy closed it.
        return f"The call did not pass. {error}."


class Page(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        if self.path != "/":
            self.send_error(404)
            return
        lines = [
            "Polder example app",
            "",
            f"HTTPS_PROXY is {os.environ.get('HTTPS_PROXY', 'not set')}",
            "",
            f"{DECLARED_HOST}, declared in the contract:",
            call(DECLARED_HOST),
            "",
            f"{UNDECLARED_HOST}, not declared in the contract:",
            call(UNDECLARED_HOST),
            "",
        ]
        body = "\n".join(lines).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def stop(signum: int, frame: FrameType | None) -> None:
    """Ends the app. Python calls it with these two arguments when a signal arrives."""
    sys.exit(0)


if __name__ == "__main__":
    # Docker and Kubernetes stop a container by sending the signal SIGTERM to its first
    # process, which is this program. Linux drops that signal unless the first process
    # has named a function to receive it. The container is then killed by force after a
    # wait, which is 10 seconds with "docker stop". With the line below, the app stops
    # at once.
    signal.signal(signal.SIGTERM, stop)
    # Ctrl-C in a terminal sends the signal SIGINT. Python answers it with an error and
    # prints a traceback. With the line below, the app stops with no error instead.
    signal.signal(signal.SIGINT, stop)
    ThreadingHTTPServer(("", PORT), Page).serve_forever()
