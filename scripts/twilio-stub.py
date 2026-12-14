#!/usr/bin/env python3
# A far end that accepts: answers Twilio's Messages.json with 201 and a SID, records To/Body to a log, sends nothing anywhere.
# internal/twiliostub is the same far end in-process, for the suite; a gate lane's server is another process and needs one it can be pointed at.
import sys, json, http.server, urllib.parse, time
port, log = int(sys.argv[1]), sys.argv[2]
n = 0
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_POST(self):
        global n
        if not self.path.endswith('/Messages.json'):
            self.send_response(404); self.end_headers(); return
        body = self.rfile.read(int(self.headers.get('Content-Length') or 0)).decode()
        form = urllib.parse.parse_qs(body)
        n += 1; sid = 'SM%032d' % n
        with open(log, 'a') as f:
            f.write(json.dumps({'at': time.strftime('%Y-%m-%dT%H:%M:%S'), 'sid': sid, 'to': form.get('To', [''])[0], 'body': form.get('Body', [''])[0], 'media': form.get('MediaUrl', [''])[0]}) + '\n')
        out = json.dumps({'sid': sid, 'status': 'queued'}).encode()
        self.send_response(201); self.send_header('Content-Type', 'application/json'); self.send_header('Content-Length', str(len(out))); self.end_headers(); self.wfile.write(out)
http.server.ThreadingHTTPServer(('127.0.0.1', port), H).serve_forever()
