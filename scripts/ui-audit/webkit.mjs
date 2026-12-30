// Keep these syntactic: a named callback or an options variable needs review, not a guess.
const stableTableKey = {
  create(context) {
    return {
      JSXOpeningElement(node) {
        const name = node.name.type === 'JSXMemberExpression' ? node.name.property : node.name;
        if (name.name !== 'DataTable') return;
        for (const prop of node.attributes) {
          if (prop.name?.name !== 'getRowKey') continue;
          const fn = prop.value?.expression;
          if (fn?.type === 'ArrowFunctionExpression' || fn?.type === 'FunctionExpression') {
            context.report({
              node: fn,
              message:
                'A fresh getRowKey can invalidate the entire row model. Use a module function or a callback with stable dependencies.',
            });
          }
        }
      },
    };
  },
};

const explicitWheelPassivity = {
  create(context) {
    return {
      CallExpression(node) {
        const fn = node.callee;
        if (
          fn.type !== 'MemberExpression' ||
          fn.computed ||
          fn.property.name !== 'addEventListener'
        )
          return;
        const [event, , options] = node.arguments;
        if (event?.type !== 'Literal' || event.value !== 'wheel') return;
        if (options?.type === 'ObjectExpression') {
          if (
            options.properties.some(
              (p) =>
                p.type === 'SpreadElement' ||
                p.computed ||
                (p.key.name ?? p.key.value) === 'passive',
            )
          )
            return;
        } else if (options && options.type !== 'Literal') return;
        context.report({
          node: event,
          message:
            'Specify passive: true for wheel observers. Use passive: false only when the handler must cancel scrolling. Preserve capture.',
        });
      },
    };
  },
};

export default {
  meta: { name: 'webkit' },
  rules: { 'stable-table-key': stableTableKey, 'explicit-wheel-passivity': explicitWheelPassivity },
};
