"""Uses noa like a person at a terminal: drive.py <noa> <request> <answer>..."""
import os
import sys

import pexpect

child = pexpect.spawn(sys.argv[1], [sys.argv[2]], timeout=40, encoding="utf-8", dimensions=(40, 200),
                      env=os.environ | {"NOA_DEBUG": "1"})
child.logfile_read = sys.stdout
for answer in sys.argv[3:]:
    child.expect("Apply this|Switch when|Switch now|Go back")
    child.send(answer)
child.expect(pexpect.EOF)
child.close()
print("exit code", child.exitstatus)
