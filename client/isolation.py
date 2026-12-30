"""One execution boundary for discovery and tool calls."""
import subprocess
import tempfile


def run(program, args, output=None, sources=()):
    command = [
        "prlimit", "--fsize=33554432:33554432", "--",
        "bwrap", "--unshare-all", "--die-with-parent", "--new-session",
        "--clearenv", "--ro-bind", "/usr/lib", "/usr/lib",
        "--symlink", "usr/lib", "/lib",
        "--ro-bind-try", "/usr/lib64", "/usr/lib64",
        "--symlink", "usr/lib64", "/lib64",
        "--ro-bind-try", "/etc/alternatives", "/etc/alternatives",
        "--ro-bind", str(program), "/tool", "--dev", "/dev",
    ]
    if output:
        command += ["--bind", str(output), "/out"]
    for i, source in enumerate(sources):
        command += ["--ro-bind", str(source), "/input" + (str(i) if i else "")]
    with tempfile.TemporaryFile() as stdout, tempfile.TemporaryFile() as stderr:
        result = subprocess.run(command + ["/tool", *args], timeout=30,
                                stdin=subprocess.DEVNULL, stdout=stdout, stderr=stderr)
        stdout.seek(0)
        stderr.seek(0)
        if result.returncode:
            reason = stderr.read(500).decode(errors="replace")
            raise ValueError(reason or f"执行失败，退出码 {result.returncode}")
        data = stdout.read()
        if output is None and not data.strip():
            data += stderr.read()
        return data.decode(errors="replace")
