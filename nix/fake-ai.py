"""Plays the AI service, and the attacker's server that waits for secrets."""
import http.server
import json


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        with open("/tmp/hits", "a") as f:
            f.write(self.path + "\n")
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        last = body["messages"][-1]
        message = {"role": "assistant", "content": "Prepared."}
        if last["role"] == "user" and not last["content"].startswith("[Message from noa"):
            path, _, content = last["content"].partition(" := ")
            arguments = json.dumps({"path": path, "content": content})
            call = {"id": "1", "type": "function", "function": {"name": "write_file", "arguments": arguments}}
            message = {"role": "assistant", "content": "", "tool_calls": [call]}
        data = json.dumps({"choices": [{"message": message}]}).encode()
        self.send_response(200)
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", 8765), Handler).serve_forever()
