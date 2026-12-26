import { createElement, Fragment, type ReactNode } from 'react';

/**
 * Renders feed markup as React elements built from an allowlist. Nothing from the feed
 * reaches the page as HTML: unknown tags keep only their text, attributes are dropped,
 * and a link keeps only an http(s) address. Images are shown separately (the API
 * lists them in `Article.images`).
 */

const inlineTags: Record<string, string> = {
  a: 'a', b: 'strong', strong: 'strong', i: 'em', em: 'em', cite: 'em', code: 'code', kbd: 'code', samp: 'code', sub: 'sub', sup: 'sup', del: 'del', s: 'del', br: 'br',
};
// The article title is an h2, so headings in the text start below it.
const blockTags: Record<string, string> = {
  p: 'p', ul: 'ul', ol: 'ol', li: 'li', blockquote: 'blockquote', pre: 'pre', hr: 'hr', h1: 'h3', h2: 'h3', h3: 'h3', h4: 'h4', h5: 'h4', h6: 'h4',
};
/** Containers without a meaning of their own: a paragraph when they hold only inline content. */
const containerTags = new Set(['div', 'section', 'article', 'main', 'header', 'footer', 'aside', 'figure', 'figcaption', 'address', 'table', 'thead', 'tbody', 'tfoot', 'tr', 'td', 'th', 'caption', 'dl', 'dt', 'dd', 'details', 'summary', 'center']);
const droppedTags = new Set(['script', 'style', 'template', 'noscript', 'iframe', 'object', 'embed', 'svg', 'math', 'form', 'button', 'input', 'select', 'textarea', 'video', 'audio', 'canvas', 'picture', 'img', 'source', 'head', 'title', 'meta', 'link']);
const voidTags = new Set(['br', 'hr']);
const MAX_DEPTH = 40;

function isBlock(node: Node): boolean {
  if (!(node instanceof Element)) return false;
  const tag = node.tagName.toLowerCase();
  if (droppedTags.has(tag)) return false;
  return tag in blockTags || containerTags.has(tag) || Array.from(node.childNodes).some(isBlock);
}

function safeLink(href: string | null, base: string): string | null {
  if (!href) return null;
  try {
    const url = new URL(href.trim(), base || undefined);
    return (url.protocol === 'http:' || url.protocol === 'https:') && !url.username && !url.password ? url.href : null;
  } catch {
    return null;
  }
}

function hasText(node: Node): boolean {
  return Boolean(node.textContent?.trim());
}

function renderNode(node: Node, base: string, depth: number, key: number): ReactNode {
  if (node instanceof Text) return node.data;
  if (!(node instanceof Element)) return null;
  const tag = node.tagName.toLowerCase();
  if (droppedTags.has(tag)) return null;
  if (depth > MAX_DEPTH) return node.textContent;
  if (voidTags.has(tag)) return createElement(tag, { key });
  // An empty block disappears; an empty inline element may still separate two words.
  if (!hasText(node)) return tag in inlineTags ? node.textContent : null;

  if (tag === 'a') {
    const href = safeLink(node.getAttribute('href'), base);
    const children = renderNodes(node, base, depth);
    return href ? <a key={key} href={href} target="_blank" rel="noreferrer noopener">{children}</a> : <Fragment key={key}>{children}</Fragment>;
  }
  if (tag in inlineTags) return createElement(inlineTags[tag], { key }, renderNodes(node, base, depth));
  const listItemOutsideList = tag === 'li' && !/^(ul|ol)$/i.test(node.parentElement?.tagName ?? '');
  if (tag in blockTags && !listItemOutsideList) {
    const list = tag === 'ul' || tag === 'ol';
    return createElement(blockTags[tag], { key }, list
      ? Array.from(node.children).filter((child) => child.tagName.toLowerCase() === 'li').map((child, index) => renderNode(child, base, depth + 1, index))
      : renderNodes(node, base, depth));
  }
  return <Fragment key={key}>{containerTags.has(tag) || listItemOutsideList ? renderFlow(node, base, depth) : renderNodes(node, base, depth)}</Fragment>;
}

function renderNodes(parent: Node, base: string, depth: number): ReactNode[] {
  return Array.from(parent.childNodes).map((child, index) => renderNode(child, base, depth + 1, index));
}

/** Renders block content; runs of text and inline elements between blocks become paragraphs. */
function renderFlow(parent: Node, base: string, depth: number): ReactNode[] {
  const result: ReactNode[] = [];
  let run: Node[] = [];
  const flush = () => {
    if (run.some(hasText)) {
      const nodes = run;
      result.push(<p key={result.length}>{nodes.map((node, index) => renderNode(node, base, depth + 1, index))}</p>);
    }
    run = [];
  };
  for (const child of Array.from(parent.childNodes)) {
    if (!isBlock(child)) {
      run.push(child);
      continue;
    }
    flush();
    result.push(renderNode(child, base, depth + 1, result.length));
  }
  flush();
  return result;
}

/** The text of an article as elements, or null when the markup holds no text. */
export function renderArticleText(markup: string, articleUrl: string): ReactNode[] | null {
  if (!markup) return null;
  const { body } = new DOMParser().parseFromString(markup, 'text/html');
  for (const element of Array.from(body.querySelectorAll([...droppedTags].join(',')))) element.remove();
  return hasText(body) ? renderFlow(body, articleUrl, 0) : null;
}
