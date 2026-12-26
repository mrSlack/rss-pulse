import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { stripMarkup } from '../../src/api';
import { renderArticleText } from '../../src/richText';

function html(markup: string) {
  return render(<div>{renderArticleText(markup, 'https://example.com/posts/1')}</div>).container.firstElementChild!.innerHTML;
}

afterEach(() => cleanup());

it('keeps words of neighbouring blocks apart in the card text', () => {
  expect(stripMarkup('<h2>One</h2><p>Two<br>three</p><ul><li>four</li><li>fi<b>ve</b></li></ul>')).toBe('One Two three four five');
});

describe('renderArticleText', () => {
  it('keeps paragraphs, lists, emphasis and links', () => {
    expect(html('<h1>Top</h1><p>One <b>bold</b> <i>word</i></p><ul> <li>a</li> <li>b</li> </ul><p><a href="../about" onclick="x()" style="color:red">About</a></p>'))
      .toBe('<h3>Top</h3><p>One <strong>bold</strong> <em>word</em></p><ul><li>a</li><li>b</li></ul><p><a href="https://example.com/about" target="_blank" rel="noreferrer noopener">About</a></p>');
  });

  it('turns loose text and containers into paragraphs', () => {
    expect(html('Intro <span>text</span><div>Block</div><div><div>Nested</div>tail</div><p> </p>')).toBe('<p>Intro text</p><p>Block</p><p>Nested</p><p>tail</p>');
  });

  it('never outputs scripts, handlers, embedded content or unsafe links', () => {
    const output = html(`<p>Safe<script>alert(1)</script><style>p{}</style></p><iframe src="https://evil.example"></iframe><img src=x onerror=alert(1)>
      <svg><script>alert(1)</script><a xlink:href="javascript:alert(1)">svg</a></svg><form action="https://evil.example"><input></form>
      <a href="javascript:alert(1)">js</a><a href="data:text/html,x">data</a><a href="https://user:pw@example.com/">login</a><p id="x" class="modal-card">Text</p>`);
    expect(output).not.toMatch(/script|style|iframe|img|svg|form|input|href|onerror|class|id=|alert/i);
    expect(output).toContain('Safe');
    expect(output).toContain('js');
    expect(output).toContain('<p>Text</p>');
  });

  it('returns null without text and survives deep nesting', () => {
    expect(renderArticleText('<p><img src="a.png"></p>', '')).toBeNull();
    expect(renderArticleText('', '')).toBeNull();
    expect(html('<div>'.repeat(400) + 'deep' + '</div>'.repeat(400))).toContain('deep');
  });
});
