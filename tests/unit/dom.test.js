import { describe, expect, it } from 'vitest';
import { escapeHtml, sanitizeAvatarSrc, sanitizeHttpUrl } from '../../web/src/core/dom.js';

describe('core/dom', () => {
  it('escapes HTML special characters against XSS', () => {
    expect(escapeHtml('<img src=x onerror="alert(1)">')).toBe('&lt;img src=x onerror=&quot;alert(1)&quot;&gt;');
    expect(escapeHtml("O'Reilly & Co")).toBe('O&#39;Reilly &amp; Co');
    expect(escapeHtml(null)).toBe('');
  });

  it('sanitizes HTTP(S) URLs and rejects unsafe or schemeless URLs', () => {
    expect(sanitizeHttpUrl('https://example.com/a?b=1')).toBe('https://example.com/a?b=1');
    expect(sanitizeHttpUrl('http://example.org')).toBe('http://example.org/');
    expect(sanitizeHttpUrl('example.com/page')).toBe('');
    expect(sanitizeHttpUrl('javascript:alert(1)')).toBe('');
    expect(sanitizeHttpUrl('data:text/html,<script>alert(1)</script>')).toBe('');
    expect(sanitizeHttpUrl('')).toBe('');
  });

  it('sanitizes avatar data URLs to safe raster formats only', () => {
    expect(sanitizeAvatarSrc('data:image/png;base64,iVBORw0KGgo=')).toBe('data:image/png;base64,iVBORw0KGgo=');
    expect(sanitizeAvatarSrc('data:image/jpeg;base64,/9j/4AAQ')).toBe('data:image/jpeg;base64,/9j/4AAQ');
    expect(sanitizeAvatarSrc('data:image/svg+xml;base64,PHN2Zz4=')).toBe('');
    expect(sanitizeAvatarSrc('javascript:alert(1)')).toBe('');
  });
});
