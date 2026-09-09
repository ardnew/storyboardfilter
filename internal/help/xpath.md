# XPath rules

Rules use libxml2 XPath 1.0 syntax and are evaluated against the modified
storyboard. Each match is located in the SVN baseline by its Xcode identity
(`@id` or `@sceneID`, with `@key`/position used for structural descendants),
then reverted from the baseline.

A matched node added only in the modified file is removed. A baseline-only node
cannot be selected from the modified file and is therefore not restored.

## Common XPath syntax

| Expression | Meaning |
| --- | --- |
| `//point` | Elements named `point` anywhere in the document |
| `/document/scenes` | An exact path from the document root |
| `//rect[@key="frame"]` | `rect` elements whose `key` attribute is `frame` |
| `//*[@id="abc-123"]` | Any element with a particular `id` |
| `//document/@toolsVersion` | The `toolsVersion` attribute on `document` elements |
| `//@*` | Every attribute in the document |
| `(//document\|//plugIn)/@version` | A union selecting `version` attributes on either element |
| `//constraint[1]` | The first `constraint` child in each matching context |

Quote XPath arguments at the shell so characters such as `*`, `|`, `[`, `]`,
and quotes reach storyboardfilter unchanged.

Embedded default rules are used unless `revert --no-defaults` is given. Rules
are applied in deterministic groups:

1. Embedded defaults
2. Repeated `--rule` values
3. Every `--rules-from` file
4. Every `--rules-from0` file

Values and files retain their command-line order within each group.

## Revert scope: element nodes versus attribute nodes

The final part of an XPath determines the kind of node selected and therefore
the scope reverted.

```sh
--rule '//point[@key="canvasLocation"]'
```

This selects an element node. The complete `point` element is replaced
recursively from the baseline, reverting `x`, `y`, every other attribute, child
content, and attribute order.

```sh
--rule '//point[@key="canvasLocation"]/@x'
```

This selects an attribute node. Only `x` is restored from the baseline; changes
to `y` and sibling attributes remain. The element's attribute order is
normalized to baseline order after the attribute is restored.

Select elements when every change inside them is generated noise. Select
attributes for a surgical revert that preserves other edits to the same
element. Nodes not selected by any rule retain their modified values.

