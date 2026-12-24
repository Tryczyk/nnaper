import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { mockApi, mountAppDom } from './helpers/app-dom.js';

vi.mock('../../web/src/features/auth/session.js', () => ({
  createUserProfile: vi.fn(),
  fetchUserProfiles: async () => [{ profile_id: 'p1', name: 'Auto' }],
  getActiveProfileId: () => 'p1',
  getCachedProfiles: () => [{ profile_id: 'p1', name: 'Auto' }],
  getCurrentUser: () => ({ user_id: 'u1' }),
  isAuthenticated: () => true,
  setActiveProfileId: vi.fn()
}));

import { events, EVENTS } from '../../web/src/core/events.js';
import { initParserManager } from '../../web/src/features/parser/parser-manager.js';

const $ = (id) => document.getElementById(id);
const file = (name, text = '$GPRMC') => new File([text], name);

class FakeXhr {
  static last = null;
  constructor() { this.upload = {}; this.headers = {}; FakeXhr.last = this; }
  open(method, url) { this.url = new URL(url, 'http://localhost'); }
  setRequestHeader(k, v) { this.headers[k] = v; }
  send(body) { this.body = body; }
  abort() { this.onabort(); }
  respond(status, data) { this.status = status; this.responseText = JSON.stringify(data); return this.onload(); }
}

describe('parser/parser-manager', () => {
  let jobs;
  let calls;
  let manager;

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    mountAppDom();
    jobs = [];
    calls = mockApi({ '/api/parser/jobs': () => ({ jobs, history: {} }), '/api/parser/job/j1/abort': { success: true } });
    vi.stubGlobal('XMLHttpRequest', FakeXhr);
    vi.stubGlobal('alert', vi.fn());
    FakeXhr.last = null;
    manager = initParserManager();
    manager.open();
  });

  afterEach(() => {
    $('btn-abort-parser').click();
    vi.unstubAllGlobals();
  });

  const start = async (...files) => {
    manager.addFiles(files);
    $('btn-start-parser').click();
    await vi.waitFor(() => expect(FakeXhr.last?.body).toBeTruthy());
    return FakeXhr.last;
  };

  it('queues each file once and ignores system files', () => {
    manager.addFiles([file('a.nmea'), file('a.nmea'), file('.DS_Store'), file('b.nmea')]);
    expect($('queue-count-badge').textContent).toContain('2');
    expect($('btn-start-parser').disabled).toBe(false);
    $('btn-clear-queue').click();
    expect($('btn-start-parser').disabled).toBe(true);
  });

  it('uploads, waits for the server job and reports new data', async () => {
    const updated = vi.fn();
    const off = events.on(EVENTS.TRACKS_UPDATED, updated);
    const xhr = await start(file('a.nmea'));
    expect(xhr.url.pathname).toBe('/api/parser/upload');
    expect(xhr.url.searchParams.get('filename')).toBe('a.nmea');

    manager.close();
    expect(window.alert).toHaveBeenCalled(); // w trakcie wysyłania okno zostaje otwarte
    expect($('parser-modal').style.display).not.toBe('none');

    jobs = [{ job_id: 'j1', status: 'done', percent: 100, epochs: 42, profile_id: 'p1', profile_name: 'Auto', filename: 'a.nmea' }];
    await xhr.respond(200, { job_id: 'j1' });
    await vi.waitFor(() => expect(updated).toHaveBeenCalledWith({ profile_id: 'p1' }));
    expect($('parser-success-box').style.display).not.toBe('none');
    expect($('parser-success-details').textContent).toContain('42');
    off();
  });

  it('shows the server error and allows another try', async () => {
    const xhr = await start(file('a.nmea'));
    await xhr.respond(413, { detail: 'Plik jest za duży' });
    await vi.waitFor(() => expect($('parser-file-list').textContent).toContain('Plik jest za duży'));
    expect($('btn-start-parser').disabled).toBe(false);
  });

  it('abort during upload stops the request', async () => {
    await start(file('a.nmea'));
    $('btn-abort-parser').click();
    await vi.waitFor(() => expect($('parser-file-list').textContent).toContain('Przerwano'));
  });

  it('abort of a running import tells how many points stayed and refreshes the map', async () => {
    const updated = vi.fn();
    const off = events.on(EVENTS.TRACKS_UPDATED, updated);
    const xhr = await start(file('a.nmea'));
    jobs = [{ job_id: 'j1', status: 'running', percent: 10, epochs: 5000, profile_id: 'p1', filename: 'a.nmea' }];
    xhr.respond(200, { job_id: 'j1' });
    await vi.waitFor(() => expect($('parser-current-stage').textContent).toContain('10%'));
    jobs = [{ ...jobs[0], status: 'error', stage: 'aborted', message: 'Punkty zapisane wcześniej zostają na mapie: 5000.' }];
    $('btn-abort-parser').click();
    await vi.waitFor(() => expect($('parser-current-stage').textContent).toContain('5000'), { timeout: 3000 });
    expect(updated).toHaveBeenCalledWith({ profile_id: 'p1' });
    off();
  });

  it('asks about files already imported and can skip them', async () => {
    jobs = [{ job_id: 'old', status: 'done', filename: 'a.nmea', epochs: 7, profile_id: 'p1' }];
    await new Promise((r) => setTimeout(r, 20)); // koniec synchronizacji z otwarcia okna
    const before = calls.length;
    events.emit(EVENTS.AUTH_CHANGED);
    await vi.waitFor(() => expect(calls.length).toBeGreaterThan(before));
    await new Promise((r) => setTimeout(r, 20));
    manager.addFiles([file('a.nmea')]);
    $('btn-start-parser').click();
    expect($('parser-duplicates-prompt').style.display).toBe('block');
    expect($('parser-duplicates-list').textContent).toContain('a.nmea');
    $('btn-dup-skip').click();
    await new Promise((r) => setTimeout(r, 0));
    expect(FakeXhr.last).toBeNull();
    expect($('parser-file-list').textContent).toContain('Pominięto');
  });
});
