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

/** Give the disabled checkbox a name from its own task text, not from nested tasks. */
export function nameTaskCheckboxes() {
  return (root: HtmlRoot) => {
    function visit(node: HtmlRoot | Element) {
      if (node.type === 'element' && node.tagName === 'li') {
        // A loose list keeps its first paragraph; a tight list flattens it into the item.
        const first = node.children.find(child => child.type === 'element');
        const children = first?.tagName === 'p' ? first.children : node.children;
        const checkbox = first?.tagName === 'p' ? children[0] : first;
        if (checkbox?.type === 'element' && checkbox.tagName === 'input') {
          checkbox.properties.ariaLabel = visibleTaskText(children).replace(/\s+/g, ' ').trim() || 'Task';
        }
      }

      for (const child of node.children) {
        if (child.type === 'element') {
          visit(child);
        }
      }
    }

    visit(root);
  };
}
