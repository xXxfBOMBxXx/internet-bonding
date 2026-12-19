#!/usr/bin/env python3
"""Exercise a Linux Internet Bonding binary against a local echo server."""

import ipaddress
import queue
import re
import socket
import subprocess
import sys
import threading
import time


def read_exact(connection, length):
    data = bytearray()
    while len(data) < length:
        chunk = connection.recv(length - len(data))
        if not chunk:
            raise RuntimeError("proxy closed the connection unexpectedly")
        data.extend(chunk)
    return bytes(data)


def main():
    if len(sys.argv) != 2:
        raise SystemExit(f"usage: {sys.argv[0]} LINUX_BINARY")

    binary = sys.argv[1]
    process = subprocess.Popen(
        [binary, "-listen", "127.0.0.1:0", "-refresh", "1h"],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        bufsize=1,
    )
    logs = []
    output = queue.Queue()

    def collect_output():
        for line in process.stdout:
            output.put(line.rstrip())

    threading.Thread(target=collect_output, daemon=True).start()
    listen_address = None
    source_ip = None
    deadline = time.monotonic() + 10
    try:
        while time.monotonic() < deadline and (listen_address is None or source_ip is None):
            try:
                line = output.get(timeout=0.2)
            except queue.Empty:
                if process.poll() is not None:
                    break
                continue
            logs.append(line)
            listen_match = re.search(r"SOCKS5 proxy listening on (127\.0\.0\.1:\d+)", line)
            path_match = re.search(r"\s+\S+ \((\d+(?:\.\d+){3})\)\s*$", line)
            if listen_match:
                listen_address = listen_match.group(1)
            if path_match:
                source_ip = str(ipaddress.IPv4Address(path_match.group(1)))

        if listen_address is None or source_ip is None:
            raise RuntimeError("proxy did not start with a usable IPv4 egress path")

        echo_listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        echo_listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        echo_listener.bind((source_ip, 0))
        echo_listener.listen(1)
        echo_port = echo_listener.getsockname()[1]
        echo_listener.settimeout(5)

        def echo_once():
            try:
                upstream, _ = echo_listener.accept()
                with upstream:
                    while True:
                        chunk = upstream.recv(4096)
                        if not chunk:
                            return
                        upstream.sendall(chunk)
            except OSError:
                return

        echo_thread = threading.Thread(target=echo_once, daemon=True)
        echo_thread.start()

        listen_host, listen_port = listen_address.rsplit(":", 1)
        with socket.create_connection((listen_host, int(listen_port)), timeout=5) as client:
            client.settimeout(5)
            client.sendall(b"\x05\x01\x00")
            if read_exact(client, 2) != b"\x05\x00":
                raise RuntimeError("SOCKS5 no-authentication negotiation failed")
            request = b"\x05\x01\x00\x01" + socket.inet_aton(source_ip) + echo_port.to_bytes(2, "big")
            client.sendall(request)
            response = read_exact(client, 10)
            if response[1] != 0:
                raise RuntimeError(f"SOCKS5 CONNECT failed with reply {response[1]}")
            payload = b"internet-bonding Linux smoke test"
            client.sendall(payload)
            if read_exact(client, len(payload)) != payload:
                raise RuntimeError("SOCKS5 relayed payload did not match")

        echo_listener.close()
        echo_thread.join(timeout=5)
        print(f"Linux binary SOCKS5 smoke test passed using source address {source_ip}")
    except Exception as error:
        details = "\n".join(logs)
        raise SystemExit(f"{error}\nProxy output:\n{details}") from error
    finally:
        if process.poll() is None:
            process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


if __name__ == "__main__":
    main()
