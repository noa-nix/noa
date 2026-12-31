"""Uses noa like a person at a terminal: drive.py <noa> <request> <answer>...

An answer with = is typed at the question that has the text before it. A single letter answers noa, a capital one only once the check is done, and d
looks at the details. S agrees to the setup, M commits
something else before it says yes, and anything longer is a password for sudo."""
import os
import subprocess
import sys

import pexpect

child = pexpect.spawn(sys.argv[1], sys.argv[2].split(" ", 1) if sys.argv[2].startswith(("continue ", "remove ")) else [sys.argv[2]], timeout=40, encoding="utf-8", dimensions=(40, 200),
                      env=os.environ | {"NOA_DEBUG": "1"})
child.logfile_read = sys.stdout
for answer in sys.argv[3:]:
    if "=" in answer:
        question, _, line = answer.partition("=")
        child.expect_exact(question)
        child.sendline(line)
        continue
    if len(answer) > 1:
        child.expect("password for alice: ")
        child.sendline(answer)
        continue
    if answer == "S":
        child.expect("Set this up")
        child.sendline("y")
        continue
    if answer == "M":
        child.expect("Apply this")
        subprocess.run(["git", "-C", os.path.expanduser("~/config"), "commit", "-q", "--allow-empty", "-m", "meanwhile"], check=True)
        child.send("y")
        continue
    if answer.isupper():
        child.expect(r"Apply this\?")
        child.send(answer.lower())
        continue
    if answer == "d":
        child.expect("Apply this")
        child.send("d")
        child.expect("close")
        child.send("q")
        continue
    child.expect("Apply this|Switch when|Switch now|Go back")
    child.send(answer)
if child.expect([pexpect.EOF, "Anything else"]):
    child.sendline("")
    child.expect(pexpect.EOF)
child.close()
print("exit code", child.exitstatus)
