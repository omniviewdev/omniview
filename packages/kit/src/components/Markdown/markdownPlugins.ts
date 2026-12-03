import type { Element, ElementContent, Root as HtmlRoot } from 'hast';
import type { Root, RootContent } from 'mdast';

/** Footnote targets are effectively opaque. In particular, a second reference to `a` must not collide with a reference to `a-2`. */
export function disambiguateFootnotes() {
  return (root: Root) => {
    const identifiers = new Map<string, string>();
    function visit(node: Root | RootContent) {
      if (node.type === 'footnoteDefinition' || node.type === 'footnoteReference') {
        let identifier = identifiers.get(node.identifier);
        if (identifier === undefined) {
          identifier = String(identifiers.size + 1);
          identifiers.set(node.identifier, identifier);
        }

        node.identifier = identifier;
      }

      if ('children' in node) {
        for (const child of node.children) {
          visit(child);
        }
      }
    }

    visit(root);
  };
}

function visibleTaskText(children: readonly ElementContent[]): string {
  let text = '';
  for (const child of children) {
    if (child.type === 'text') {
      text += child.value;
    } else if (child.type === 'element') {
      if (child.tagName === 'img' && typeof child.properties.alt === 'string') {
        text += child.properties.alt;
      } else if (child.tagName === 'br') {
        text += ' ';
      } else if (child.tagName !== 'ul' && child.tagName !== 'ol') {
        text += visibleTaskText(child.children);
      }
    }
  }

  return text;
}

// GFM can emit a footnote link inside another Markdown link. Move the superscript just after that link.
function detachFootnotes(parent: Element, notes?: Element[]): Element[] | undefined {
  let end = 0;
  for (const child of parent.children) {
    if (child.type === 'element') {
      if (child.tagName === 'sup' && child.children.some(ref => ref.type === 'element' && ref.properties.dataFootnoteRef !== undefined)) {
        (notes ??= []).push(child);
        continue;
      }

      notes = detachFootnotes(child, notes);
    }

    if (parent.children[end] !== child) {
      parent.children[end] = child;
    }

    end += 1;
  }

  if (end !== parent.children.length) {
    parent.children.length = end;
  }

  return notes;
}

export function prepareMarkdownHtml() {
  return (root: HtmlRoot) => {
    function visit(node: HtmlRoot | Element) {
      if (node.type === 'element' && node.tagName === 'li') {
        // Give the disabled checkbox a name from its own task text, not from nested tasks.
        // A loose list keeps its first paragraph; a tight list flattens it into the item.
        const first = node.children.find(child => child.type === 'element');
        const children = first?.tagName === 'p' ? first.children : node.children;
        const checkbox = first?.tagName === 'p' ? children[0] : first;
        if (checkbox?.type === 'element' && checkbox.tagName === 'input') {
          checkbox.properties.ariaLabel = visibleTaskText(children).replace(/\s+/g, ' ').trim() || 'Task';
        }
      }

      for (let index = 0; index < node.children.length; index += 1) {
        const child = node.children[index];
        if (child?.type !== 'element') {
          continue;
        }

        if (child.tagName === 'a') {
          const notes = detachFootnotes(child);
          if (notes !== undefined) {
            node.children.splice(index + 1, 0, ...notes);
            index += notes.length;
          }
        }

        visit(child);
      }
    }

    visit(root);
  };
}
