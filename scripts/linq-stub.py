#!/usr/bin/env python3
# A far end that accepts: answers the Linq partner API for sends, tapbacks, read marks and typing, records each call to a log, sends nothing anywhere.
# internal/linqstub is the same far end in-process, for the suite; a gate lane's server is another process and needs one it can be pointed at.
import sys, json, http.server, time
port, log = int(sys.argv[1]), sys.argv[2]
n = 0
PREFIX = '/api/partner/v3'
def note(row):
    row['at'] = time.strftime('%Y-%m-%dT%H:%M:%S')
    with open(log, 'a') as f:
        f.write(json.dumps(row) + '\n')
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def answer(self, status, body=None):
        out = json.dumps(body or {}).encode()
        self.send_response(status); self.send_header('Content-Type', 'application/json'); self.send_header('Content-Length', str(len(out))); self.end_headers(); self.wfile.write(out)
    def read(self):
        raw = self.rfile.read(int(self.headers.get('Content-Length') or 0)) or b'{}'
        try:
            return json.loads(raw.decode())
        except ValueError:
            return {}
    def do_DELETE(self):
        if self.path.startswith(PREFIX + '/chats/') and self.path.endswith('/typing'):
            note({'call': 'typing.stop', 'chat': self.path.split('/')[-2]})
            self.send_response(204); self.end_headers(); return
        self.send_response(404); self.end_headers()
    def do_POST(self):
        global n
        rest = self.path[len(PREFIX):] if self.path.startswith(PREFIX) else ''
        if not rest:
            self.send_response(404); self.end_headers(); return
        body = self.read()
        if rest == '/messages' or (rest.startswith('/chats/') and rest.endswith('/messages')):
            n += 1
            chat = rest.split('/')[2] if rest.startswith('/chats/') else '11111111-0000-4000-8000-%012d' % n
            message = '00000000-0000-4000-8000-%012d' % n
            parts = (body.get('message') or {}).get('parts') or []
            note({'call': 'send', 'chat': chat, 'message': message, 'to': body.get('to') or [],
                  'text': '\n'.join(p.get('value', '') for p in parts if p.get('type') == 'text'),
                  'media': [p.get('url', '') for p in parts if p.get('type') == 'media']})
            sent = {'chat_id': chat, 'message': {'id': message, 'delivery_status': 'pending', 'parts': parts}}
            if rest == '/messages':
                sent.update({'created_new_chat': True, 'from': '+12025551234', 'is_group': False,
                             'from_selection': {'reason': 'new_best_number', 'reused_existing_chat': False}})
            self.answer(201, sent)
            return
        if rest.startswith('/chats/') and rest.endswith('/read'):
            note({'call': 'read', 'chat': rest.split('/')[2]})
            self.answer(200, {'success': True}); return
        if rest.startswith('/chats/') and rest.endswith('/typing'):
            note({'call': 'typing.start', 'chat': rest.split('/')[2]})
            self.send_response(204); self.end_headers(); return
        if rest.startswith('/messages/') and rest.endswith('/reactions'):
            note({'call': 'reaction', 'message': rest.split('/')[2], 'operation': body.get('operation'),
                  'type': body.get('type'), 'emoji': body.get('custom_emoji')})
            self.answer(200, {'message': 'Reaction processed', 'status': 'accepted'}); return
        self.send_response(404); self.end_headers()
http.server.ThreadingHTTPServer(('127.0.0.1', port), H).serve_forever()
