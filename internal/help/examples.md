# Examples

Apply the embedded defaults against `HEAD`, back up `Main.storyboard` with a
timestamp, and replace it with the filtered result:

```sh
storyboardfilter revert Main.storyboard
```

Revert only `x` and `y` on frame rects while preserving width and height
changes:

```sh
storyboardfilter revert \
  --no-defaults \
  --rule '//rect[@key="frame"]/@x' \
  --rule '//rect[@key="frame"]/@y' \
  Main.storyboard
```

Revert complete frame and canvas-location elements, including all attributes:

```sh
storyboardfilter revert \
  --no-defaults \
  --rule '//rect[@key="frame"]' \
  --rule '//point[@key="canvasLocation"]' \
  Main.storyboard
```

Revert all changes to elements with the specified custom class:

```sh
storyboardfilter revert \
  --no-defaults \
  --rule '//*[@customClass="MyCustomView"]' \
  Main.storyboard
```

Revert all changes to elements with the specified `id` or `sceneID`:

```sh
storyboardfilter revert \
  --no-defaults \
  --rule '//*[@id="abc-123" or @sceneID="def-456"]' \
  Main.storyboard
```

Revert selected document/plugin metadata attributes with one XPath union:

```sh
storyboardfilter revert --rule \
  '(//document|//plugIn)/@*[name()="version" or name()="toolsVersion"]' \
  Main.storyboard
```

Load newline- and NUL-delimited rule files after command-line rules:

```sh
storyboardfilter revert \
  --rule '//@toolsVersion' \
  --rules-from 'layout.xpath' \
  --rules-from0 'generated.xpath0' \
  Main.storyboard
```

Compare against revision `1234` and write to a directory without overwriting
the modified storyboard. Missing output directories are created:

```sh
storyboardfilter revert --revision 1234 --output clean/ Main.storyboard
```

Use an explicit repository URL, normalize sibling-element order, and write the
result to standard output. The `@` in the URL is literal:

```sh
storyboardfilter revert \
  --base 'ssh+svn://user@example.com/project/Main.storyboard' \
  --revision BASE \
  --normalize \
  --output stdout \
  Main.storyboard
```

Read modified XML from standard input. A non-stdin baseline is required, and
output defaults to standard output:

```sh
storyboardfilter revert --base https://example/Main.storyboard stdin \
  < Main.storyboard
```

Read baseline XML from standard input for a regular modified file. `--revision`
is not valid for a streamed baseline:

```sh
storyboardfilter revert --base stdin --output stdout Main.storyboard \
  < Baseline.storyboard
```
