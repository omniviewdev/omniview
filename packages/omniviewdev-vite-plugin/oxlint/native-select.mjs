export const noNativeSelect = {
  meta: {
    type: "problem",
    schema: [],
    messages: { native: "Use a shared selection control instead of a native <select> in views." },
  },
  create(context) {
    return {
      'JSXOpeningElement[name.type="JSXIdentifier"][name.name="select"]'(node) {
        context.report({ node: node.name, messageId: "native" });
      },
    };
  },
};
