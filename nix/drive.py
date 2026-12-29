"""Uses noa like a person at a terminal: drive.py <request> <answer>..."""
import os
import sys

import pexpect

child = pexpect.spawn("noa", [sys.argv[1]], timeout=40, encoding="utf-8", dimensions=(40, 200),
                      env=os.environ | {"NOA_DEBUG": "1"})
child.logfile_read = sys.stdout
for answer in sys.argv[2:]:
    child.expect("Apply this")
    child.sendline(answer)
child.expect(pexpect.EOF)
child.close()
print("exit code", child.exitstatus)
