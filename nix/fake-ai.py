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
        with open("/tmp/asked", "a") as f:
            f.write("x")
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        last = body["messages"][-1]
        message = {"role": "assistant", "content": "Prepared."}
        # What the user says when a conversation goes on
        said = last["content"].split("The user now says: ")[-1]
        if said.startswith("The configuration changed while"):
            said = [m["content"] for m in body["messages"] if m["role"] == "user" and " := " in m["content"]][0]
        asked = [m["content"] for m in body["messages"] if m["role"] == "user"]
        # A failed build of this request is repaired, if its log reached the AI
        repair = any("host.nix := fixable" in m for m in asked) and "building it failed" in asked[-1] and "FileNotFoundError: search_scorer.js" in asked[-1]
        # The first repair keeps the part that failed, the second one works
        again = any("host.nix := fixable" in m for m in asked) and "still builds manual-1.0-doc" in asked[-1]
        if last["role"] == "tool" and body["messages"][-2]["tool_calls"][0]["function"]["name"] == "read_log":
            message["content"] = "The log says: " + said
        elif last["role"] == "tool" and (repair or again):
            message["content"] = "The manual could not be built.\n\n- It is left out.\n\nLog: FileNotFoundError: search_scorer.js"
        elif last["role"] == "user" and (repair or again):
            content = "warn" if again else "still-broken"
            call = {"id": "1", "type": "function", "function": {"name": "write_file", "arguments": json.dumps({"path": "host.nix", "content": content})}}
            message = {"role": "assistant", "content": "", "tool_calls": [call]}
        elif last["role"] == "user" and said == "how many":
            message["content"] = f"I see {len(body['messages'])} messages."
        elif last["role"] == "user" and not said.startswith("[Message from noa"):
            name, arguments = "read_log", {"unit": said.removeprefix("log ")}
            if not said.startswith("log "):
                path, _, content = said.partition(" := ")
                name, arguments = "write_file", {"path": path, "content": content}
            call = {"id": "1", "type": "function", "function": {"name": name, "arguments": json.dumps(arguments)}}
            message = {"role": "assistant", "content": "", "tool_calls": [call]}
        data = json.dumps({"choices": [{"message": message}]}).encode()
        self.send_response(200)
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", 8765), Handler).serve_forever()
