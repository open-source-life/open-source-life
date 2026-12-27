"""Generic read clients and credential loader. Credentials never enter archive payloads or logs."""
from contextlib import contextmanager
import fcntl
import json
import os
from pathlib import Path
import time
import urllib.error
import urllib.parse
import urllib.request

from archive_io import atomic_json
from worker_paths import COLLECTORS, PRIVATE

VAULT_SECRETS = PRIVATE


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class _Response:
    def __init__(self, status_code, headers, content):
        self.status_code = status_code
        self.headers = headers
        self.content = content

    @property
    def text(self):
        return self.content.decode('utf-8', errors='replace')

    def json(self):
        return json.loads(self.content.decode('utf-8'))


class _HTTPClient:
    def __init__(self, timeout=45, follow_redirects=False):
        self.timeout = timeout
        self.opener = (
            urllib.request.build_opener()
            if follow_redirects
            else urllib.request.build_opener(_NoRedirect())
        )

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()

    def close(self):
        pass

    def _merge_params(self, url, params):
        if not params:
            return url
        parts = urllib.parse.urlsplit(url)
        query = urllib.parse.parse_qsl(parts.query, keep_blank_values=True)
        items = params.items() if isinstance(params, dict) else params
        for k, v in items:
            if v is not None:
                query.append((k, v))
        return urllib.parse.urlunsplit((
            parts.scheme,
            parts.netloc,
            parts.path,
            urllib.parse.urlencode(query, doseq=True),
            parts.fragment,
        ))

    def request(self, method, url, params=None, headers=None, data=None, json_body=None):
        req_url = self._merge_params(url, params)
        req_headers = dict(headers or {})
        header_keys = {k.lower() for k in req_headers}
        body = None
        if json_body is not None:
            body = json.dumps(json_body).encode('utf-8')
            if 'content-type' not in header_keys:
                req_headers['Content-Type'] = 'application/json'
        elif data is not None:
            if isinstance(data, dict):
                body = urllib.parse.urlencode(data, doseq=True).encode('utf-8')
                if 'content-type' not in header_keys:
                    req_headers['Content-Type'] = 'application/x-www-form-urlencoded'
            elif isinstance(data, str):
                body = data.encode('utf-8')
            else:
                body = data
        req = urllib.request.Request(req_url, data=body, headers=req_headers, method=method)
        try:
            with self.opener.open(req, timeout=self.timeout) as resp:
                return _Response(resp.status, resp.headers, resp.read())
        except urllib.error.HTTPError as exc:
            try:
                content = exc.read()
            finally:
                exc.close()
            return _Response(exc.code, exc.headers, content)

    def get(self, url, params=None, headers=None):
        return self.request('GET', url, params=params, headers=headers)

    def post(self, url, params=None, headers=None, data=None, json=None):
        return self.request('POST', url, params=params, headers=headers, data=data, json_body=json)


class NeedsConnection(Exception):
    pass


class RetryLater(Exception):
    def __init__(self, seconds, message='Provider rate limit'):
        super().__init__(message)
        self.seconds = seconds


def load(path):
    if not path.exists():
        raise NeedsConnection('Authorization required')
    return json.loads(path.read_text())


def _provider_auth_config(provider, override=None):
    config = {}
    auth_file = COLLECTORS / 'auth.json'
    if auth_file.is_file():
        try:
            all_auth = json.loads(auth_file.read_text())
            if isinstance(all_auth, dict) and isinstance(all_auth.get(provider), dict):
                config.update(all_auth[provider])
        except (OSError, ValueError):
            pass
    if isinstance(override, dict):
        config.update(override)
    return config


@contextmanager
def token_lock(provider):
    PRIVATE.mkdir(parents=True, exist_ok=True, mode=0o700)
    with (PRIVATE / (provider + '-refresh.lock')).open('a') as handle:
        fcntl.flock(handle, fcntl.LOCK_EX)
        try:
            yield
        finally:
            fcntl.flock(handle, fcntl.LOCK_UN)


def save_connection(provider, token):
    with token_lock(provider):
        atomic_json(PRIVATE / (provider + '-token.json'), token)


def _refresh_oauth2(token, cfg, path, doc):
    refresh_url = cfg.get('refresh_url') or token.get('token_url')
    if not refresh_url or not token.get('refresh_token'):
        raise NeedsConnection('Authorization expired; reconnect this source')
    data = {'grant_type': 'refresh_token', 'refresh_token': token['refresh_token']}
    client_id = token.get('client_id') or cfg.get('client_id')
    client_secret = token.get('client_secret') or cfg.get('client_secret')
    client_file = token.get('client_file') or cfg.get('client_file')
    if client_file and (not client_id or not client_secret):
        client_path = Path(client_file)
        if not client_path.is_absolute():
            client_path = PRIVATE / client_path
        client_doc = load(client_path)
        creds = client_doc.get('installed') or client_doc.get('web') or client_doc
        client_id = client_id or creds.get('client_id')
        client_secret = client_secret or creds.get('client_secret')
    if client_id:
        data['client_id'] = client_id
    if client_secret:
        data['client_secret'] = client_secret
    with _HTTPClient(timeout=30, follow_redirects=False) as client:
        response = client.post(refresh_url, data=data)
    if response.status_code in (400, 401, 403):
        raise NeedsConnection('Authorization expired; reconnect this source')
    if response.status_code != 200:
        raise RuntimeError('Token refresh HTTP ' + str(response.status_code))
    fresh = response.json()
    fresh.pop('id_token', None)
    token.update(fresh)
    if 'expires_in' in fresh:
        token['expires_at'] = time.time() + fresh['expires_in']
        expiry_ms_field = cfg.get('expiry_ms_field')
        if expiry_ms_field:
            token[expiry_ms_field] = int(token['expires_at'] * 1000)
    atomic_json(path, doc)


def _resolve_auth(provider, cfg):
    header = cfg.get('header')
    env_candidates = []
    if cfg.get('env_var'):
        env_candidates.append(cfg['env_var'])
    env_candidates.extend([provider.upper().replace('-', '_') + '_TOKEN', 'TOKEN', 'API_KEY', 'ACCESS_TOKEN'])
    for env_name in env_candidates:
        token = os.environ.get(env_name)
        if token:
            if header:
                return token, {header: token}
            return token, {'Authorization': 'Bearer ' + token}

    token_json = os.environ.get('TOKEN_JSON')
    if token_json:
        try:
            doc = json.loads(token_json)
            section = cfg.get('token_section')
            token_obj = doc[section] if (section and isinstance(doc, dict) and section in doc) else doc
            if isinstance(token_obj, dict):
                tok = token_obj.get('access_token') or token_obj.get('token') or token_obj.get('api_key')
                if tok:
                    if header and token_obj.get('token_type') != 'Bearer':
                        return tok, {header: tok}
                    return tok, {'Authorization': 'Bearer ' + tok}
        except (ValueError, KeyError, TypeError):
            pass

    token_file = cfg.get('token_file') or (provider + '-token.json')
    path = Path(token_file) if Path(token_file).is_absolute() else PRIVATE / token_file
    mode = cfg.get('mode', 'auto')
    connect_msg = cfg.get('connect_message') or ('Connect ' + provider + ' using credentials')

    if not path.exists():
        raise NeedsConnection(connect_msg)

    if mode == 'static':
        creds = load(path)
        token = creds.get('token') or creds.get('access_token') or creds.get('api_key')
        if not token:
            raise NeedsConnection(connect_msg)
        header = cfg.get('header')
        return token, ({header: token} if header else {'Authorization': 'Bearer ' + token})

    with token_lock(provider):
        doc = load(path)
        section = cfg.get('token_section')
        token_obj = doc[section] if section else doc

        if mode == 'api_key_or_oauth2':
            api_key = token_obj.get('api_key') or token_obj.get('token')
            if api_key and token_obj.get('token_type') != 'Bearer':
                header = cfg.get('header') or 'X-API-Key'
                return api_key, {header: api_key}

        if token_obj.get('access_token'):
            expiry_ms_field = cfg.get('expiry_ms_field')
            expires = (token_obj.get(expiry_ms_field, 0) / 1000) if expiry_ms_field else token_obj.get('expires_at', 0)
            if expires and expires < time.time() + 60 and token_obj.get('refresh_token'):
                _refresh_oauth2(token_obj, cfg, path, doc)
            return token_obj['access_token'], {'Authorization': 'Bearer ' + token_obj['access_token']}

        token = token_obj.get('token') or token_obj.get('api_key')
        if token:
            header = cfg.get('header')
            return token, ({header: token} if header else {'Authorization': 'Bearer ' + token})

    raise NeedsConnection(connect_msg)


def auth_headers(provider, auth=None):
    return _resolve_auth(provider, _provider_auth_config(provider, auth))


def access_token(provider, auth=None):
    token, _ = auth_headers(provider, auth)
    return token


class ReadClient:
    def __init__(self, provider, base, auth=None):
        self.provider = provider
        self.base = base
        self.auth_config = _provider_auth_config(provider, auth)
        self.client = _HTTPClient(timeout=45, follow_redirects=False)
        self.token, self.headers = _resolve_auth(provider, self.auth_config)

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.client.close()

    def _url(self, path):
        if path.startswith('https://'):
            if not path.startswith(self.base):
                raise RuntimeError('Unexpected pagination destination')
            return path
        return self.base + path

    def get(self, path, params=None, allow_not_found=False):
        response = self.client.get(self._url(path), params=params, headers=self.headers)
        if allow_not_found and response.status_code == 404:
            return None
        return self.decode(response)

    def post(self, path, json=None, params=None):
        response = self.client.post(self._url(path), params=params, json=json, headers=self.headers)
        return self.decode(response)

    def decode(self, response):
        if response.status_code == 403 and self.auth_config.get('retry_403_substring'):
            try:
                message = response.json().get('error', {}).get('message', '')
            except ValueError:
                message = ''
            if str(self.auth_config['retry_403_substring']).lower() in message.lower():
                raise RetryLater(
                    int(self.auth_config.get('retry_403_seconds', 300)),
                    self.auth_config.get('retry_403_message', 'Source temporarily unavailable from this network'),
                )
        if response.status_code in (401, 403):
            raise NeedsConnection('Read access unavailable; reconnect this source')
        if response.status_code == 429:
            try:
                seconds = max(15, int(response.headers.get('Retry-After', '60')))
            except ValueError:
                seconds = 60
            quota_retry = self.auth_config.get('quota_429_retry_seconds')
            if quota_retry:
                try:
                    message = str(response.json().get('message', ''))
                except ValueError:
                    message = ''
                if 'quota' in message.lower() or 'limit' in message.lower():
                    raise RetryLater(
                        max(seconds, int(quota_retry)),
                        self.auth_config.get('quota_429_message', 'API read quota exhausted; waiting for reset'),
                    )
            raise RetryLater(seconds)
        if response.status_code >= 500:
            raise RetryLater(60, 'Provider temporarily unavailable')
        if response.status_code == 204:
            return None
        if response.status_code != 200:
            raise RuntimeError('Provider HTTP ' + str(response.status_code))
        return response.json()

    def pages(self, path, params, key='items', token_key='nextPageToken', param_key='pageToken'):
        output = []
        seen = set()
        params = dict(params)
        for _ in range(10000):
            page = self.get(path, params)
            if not isinstance(page, dict):
                raise ValueError('Expected paginated object')
            batch = page.get(key)
            if batch is None:
                batch = []
            if not isinstance(batch, list):
                raise ValueError('Missing paginated records')
            output.extend(batch)
            cursor = page.get(token_key)
            if not cursor:
                return output
            if cursor in seen:
                raise ValueError('Repeated pagination cursor')
            seen.add(cursor)
            params[param_key] = cursor
        raise ValueError('Pagination limit reached')
