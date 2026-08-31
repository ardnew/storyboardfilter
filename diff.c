#include <libxml/parser.h>
#include <libxml/tree.h>
#include <libxml/xpath.h>
#include <libxml/xpathInternals.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Safely grab attribute text from a node
xmlChar *get_node_attr(xmlNodePtr node, const char *attr_name) {
  for (xmlAttrPtr attr = node->properties; attr != NULL; attr = attr->next) {
    if (strcmp((const char *)attr->name, attr_name) == 0)
      return xmlNodeListGetString(node->doc, attr->children, 1);
  }
  return NULL;
}

// Look up a specific attribute by name in a list
xmlAttrPtr find_attribute(xmlAttrPtr list, const char *name) {
  for (xmlAttrPtr attr = list; attr != NULL; attr = attr->next) {
    if (strcmp((const char *)attr->name, name) == 0)
      return attr;
  }
  return NULL;
}

// Known Xcode storyboard identity attributes, in priority order.
// These serve as globally-unique anchors for build_identity_path.
static const char *const identity_attr_names[] = {
    "id",       // primary Xcode element UUID (e.g. "BYZ-38-t0r")
    "sceneID",  // scene-level UUID (e.g. "tne-QT-ifu-scene")
    NULL};

// normalize_attribute_order reorders the attribute list of mod_elem to match
// the attribute order of baseline_elem. Attributes present in mod_elem but
// absent in baseline_elem are moved to the end in their original relative order.
// This eliminates spurious ordering-only differences in the serialised output.
void normalize_attribute_order(xmlNodePtr mod_elem, xmlNodePtr baseline_elem) {
  if (!mod_elem || !baseline_elem || !mod_elem->properties)
    return;

  // Count and snapshot all attribute name/value pairs from mod_elem.
  int n = 0;
  for (xmlAttrPtr a = mod_elem->properties; a; a = a->next)
    n++;

  xmlChar **names = (xmlChar **)malloc((size_t)n * sizeof(xmlChar *));
  xmlChar **vals = (xmlChar **)malloc((size_t)n * sizeof(xmlChar *));
  int *used = (int *)calloc((size_t)n, sizeof(int));
  if (!names || !vals || !used) {
    free(names);
    free(vals);
    free(used);
    return;
  }

  int i = 0;
  for (xmlAttrPtr a = mod_elem->properties; a; a = a->next, i++) {
    names[i] = xmlStrdup(a->name);
    vals[i] = xmlNodeListGetString(mod_elem->doc, a->children, 1);
  }

  // Remove all existing attributes (frees the xmlAttr nodes).
  while (mod_elem->properties)
    xmlRemoveProp(mod_elem->properties);

  // Re-add in baseline order.
  for (xmlAttrPtr b = baseline_elem->properties; b; b = b->next) {
    for (int j = 0; j < n; j++) {
      if (!used[j] && names[j] && xmlStrEqual(names[j], b->name)) {
        xmlSetProp(mod_elem, names[j], vals[j] ? vals[j] : (xmlChar *)"");
        used[j] = 1;
        break;
      }
    }
  }

  // Re-add extras present in modified but not in baseline, preserving their
  // original relative order.
  for (int j = 0; j < n; j++) {
    if (!used[j] && names[j])
      xmlSetProp(mod_elem, names[j], vals[j] ? vals[j] : (xmlChar *)"");
  }

  for (int j = 0; j < n; j++) {
    if (names[j])
      xmlFree(names[j]);
    if (vals[j])
      xmlFree(vals[j]);
  }
  free(names);
  free(vals);
  free(used);
}

// build_identity_path constructs an XPath that locates `node` using id/key
// identity attributes rather than positional indices.
//
// Strategy:
//   1. Walk up the ancestor chain for the nearest element bearing a known
//      identity attribute (@id, @sceneID).  These are globally-unique in
//      Xcode storyboards, so //tag[@id='xyz'] is an unambiguous anchor.
//   2. Append descendant segments from the anchor to the target using
//      [@key='k'] predicates where available, or the bare tag name otherwise.
//   3. If no identity-attribute ancestor is found, build the best path
//      possible from the document root using @key predicates at each level
//      that has one; fall back to positional [N] only for levels with neither.
//   4. Attribute nodes append /@attrname to the element path.
//
// Returns an allocated xmlChar* (caller must xmlFree), or NULL on error.
xmlChar *build_identity_path(xmlNodePtr node) {
  // Peel off attribute nodes — locate the owner element, remember the name.
  const xmlChar *attr_name = NULL;
  if (node->type == XML_ATTRIBUTE_NODE) {
    attr_name = node->name;
    node = node->parent;
    if (!node || node->type != XML_ELEMENT_NODE)
      return NULL;
  }

#define IDENTITY_PATH_MAX_DEPTH 128
  xmlNodePtr ancestors[IDENTITY_PATH_MAX_DEPTH];
  int depth = 0;
  int anchor = -1;
  const char *anchor_attr = NULL; // which identity attribute matched

  for (xmlNodePtr cur = node;
       cur && cur->type == XML_ELEMENT_NODE && depth < IDENTITY_PATH_MAX_DEPTH;
       cur = cur->parent) {
    ancestors[depth] = cur;

    for (int k = 0; identity_attr_names[k]; k++) {
      xmlChar *id_val = get_node_attr(cur, identity_attr_names[k]);
      if (id_val) {
        xmlFree(id_val);
        anchor = depth;
        anchor_attr = identity_attr_names[k];
        depth++;
        goto build_path; // @id/@sceneID is globally unique — stop walking
      }
    }
    depth++;
  }

build_path:;
  xmlBufferPtr buf = xmlBufferCreate();
  if (!buf)
    return NULL;

  if (anchor >= 0) {
    // Happy path: anchor on the nearest identity-bearing element.
    // Emit //tag[@identity='value']
    xmlNodePtr anchor_node = ancestors[anchor];
    xmlChar *anchor_id = get_node_attr(anchor_node, anchor_attr);
    xmlBufferWriteChar(buf, "//");
    xmlBufferWriteCHAR(buf, anchor_node->name);
    xmlBufferWriteChar(buf, "[@");
    xmlBufferWriteChar(buf, anchor_attr);
    xmlBufferWriteChar(buf, "='");
    xmlBufferWriteCHAR(buf, anchor_id);
    xmlBufferWriteChar(buf, "']");
    xmlFree(anchor_id);

    // Descendant segments from anchor-1 down to 0 (target element).
    for (int i = anchor - 1; i >= 0; i--) {
      xmlNodePtr seg = ancestors[i];
      xmlBufferWriteChar(buf, "/");
      xmlBufferWriteCHAR(buf, seg->name);
      xmlChar *key = get_node_attr(seg, "key");
      if (key) {
        xmlBufferWriteChar(buf, "[@key='");
        xmlBufferWriteCHAR(buf, key);
        xmlBufferWriteChar(buf, "']");
        xmlFree(key);
      }
    }
  } else {
    // Fallback: build path from root using @key predicates where available,
    // positional [N] only when the element has neither identity attr nor @key.
    // ancestors[depth-1] is the topmost element we reached; build root→leaf.
    for (int i = depth - 1; i >= 0; i--) {
      xmlNodePtr seg = ancestors[i];
      xmlBufferWriteChar(buf, "/");
      xmlBufferWriteCHAR(buf, seg->name);

      // Try @key first (named role within parent).
      xmlChar *key = get_node_attr(seg, "key");
      if (key) {
        xmlBufferWriteChar(buf, "[@key='");
        xmlBufferWriteCHAR(buf, key);
        xmlBufferWriteChar(buf, "']");
        xmlFree(key);
      } else {
        // Count position among same-name siblings.
        int pos = 1;
        for (xmlNodePtr sib = seg->prev; sib; sib = sib->prev) {
          if (sib->type == XML_ELEMENT_NODE &&
              xmlStrEqual(sib->name, seg->name))
            pos++;
        }
        // Only emit [N] if there could be ambiguity (pos > 1 or a next
        // same-name sibling exists).
        int need_pos = (pos > 1);
        if (!need_pos) {
          for (xmlNodePtr sib = seg->next; sib; sib = sib->next) {
            if (sib->type == XML_ELEMENT_NODE &&
                xmlStrEqual(sib->name, seg->name)) {
              need_pos = 1;
              break;
            }
          }
        }
        if (need_pos) {
          char pos_buf[32];
          snprintf(pos_buf, sizeof(pos_buf), "[%d]", pos);
          xmlBufferWriteChar(buf, pos_buf);
        }
      }
    }
  }

  // Attribute suffix.
  if (attr_name) {
    xmlBufferWriteChar(buf, "/@");
    xmlBufferWriteCHAR(buf, (const xmlChar *)attr_name);
  }

  xmlChar *result = xmlStrdup(xmlBufferContent(buf));
  xmlBufferFree(buf);
  return result;
}

// Apply a single XPath ignore expression: evaluate against the modified doc,
// then for each matched node restore the corresponding baseline node's value.
// Nodes present in modified but absent in baseline are removed; nodes present
// in baseline but absent in modified are left alone (already gone from modified).
// Returns non-zero when the expression cannot be evaluated or memory allocation
// fails, allowing the caller to stop without running process-global cleanup.
int apply_revert_xpath(xmlDocPtr baseline, xmlDocPtr modified,
                       const char *xpath_expr) {
  xmlXPathContextPtr mctx = xmlXPathNewContext(modified);
  if (!mctx)
    return 1;

  xmlXPathObjectPtr mobj =
      xmlXPathEvalExpression((const xmlChar *)xpath_expr, mctx);
  xmlXPathFreeContext(mctx);
  if (!mobj)
    return 1;

  xmlNodeSetPtr mnodes = mobj->nodesetval;
  if (!mnodes || mnodes->nodeNr == 0) {
    xmlXPathFreeObject(mobj);
    return 0;
  }

  // Snapshot identity paths, not node pointers. Reverting an attribute calls
  // normalize_attribute_order, which replaces every attribute node on that
  // element and would leave later pointers from this nodeset dangling.
  int count = mnodes->nodeNr;
  xmlChar **paths = (xmlChar **)calloc((size_t)count, sizeof(xmlChar *));
  if (!paths) {
    xmlXPathFreeObject(mobj);
    return 1;
  }
  for (int i = 0; i < count; i++) {
    paths[i] = build_identity_path(mnodes->nodeTab[i]);
    if (!paths[i]) {
      for (int j = 0; j < i; j++)
        xmlFree(paths[j]);
      free(paths);
      xmlXPathFreeObject(mobj);
      return 1;
    }
  }
  xmlXPathFreeObject(mobj);

  for (int i = 0; i < count; i++) {
    // Re-resolve the modified node after every mutation so attribute-list and
    // subtree replacements cannot leave us with a stale libxml node pointer.
    xmlXPathContextPtr current_ctx = xmlXPathNewContext(modified);
    if (!current_ctx)
      continue;
    xmlXPathObjectPtr current_obj = xmlXPathEvalExpression(paths[i], current_ctx);
    xmlXPathFreeContext(current_ctx);
    if (!current_obj || !current_obj->nodesetval ||
        current_obj->nodesetval->nodeNr == 0) {
      if (current_obj)
        xmlXPathFreeObject(current_obj);
      continue;
    }
    xmlNodePtr mnode = current_obj->nodesetval->nodeTab[0];
    // The XPath object owns the nodeset array, not the document node. Release
    // it before any operation can unlink or replace mnode so no live XPath
    // result retains a pointer to freed tree storage.
    xmlXPathFreeObject(current_obj);

    // Find the counterpart in baseline using an identity-based XPath
    // (anchored on @id / @sceneID) rather than a positional path.
    xmlXPathContextPtr bctx = xmlXPathNewContext(baseline);
    if (!bctx)
      continue;
    xmlXPathObjectPtr bobj = xmlXPathEvalExpression(paths[i], bctx);
    xmlXPathFreeContext(bctx);

    if (!bobj || !bobj->nodesetval || bobj->nodesetval->nodeNr == 0) {
      // Node was added in modified (no baseline counterpart): remove it.
      if (mnode->type == XML_ATTRIBUTE_NODE) {
        xmlRemoveProp((xmlAttrPtr)mnode);
      } else {
        xmlUnlinkNode(mnode);
        xmlFreeNode(mnode);
      }
      if (bobj)
        xmlXPathFreeObject(bobj);
      continue;
    }

    xmlNodePtr bnode = bobj->nodesetval->nodeTab[0];

    if (mnode->type == XML_ATTRIBUTE_NODE) {
      // Revert attribute value to baseline, then normalize the parent
      // element's attribute order to match the baseline element's order.
      // This eliminates spurious ordering-only differences in the output.
      xmlChar *bval = xmlNodeListGetString(baseline, bnode->children, 1);
      if (bval) {
        xmlSetProp(mnode->parent, mnode->name, bval);
        xmlFree(bval);
      }
      // bnode->parent is the baseline element; mnode->parent is the modified.
      if (bnode->parent && mnode->parent)
        normalize_attribute_order(mnode->parent, bnode->parent);
    } else if (mnode->type == XML_ELEMENT_NODE) {
      // Revert the whole element subtree to baseline.  xmlDocCopyNode copies
      // attribute order verbatim from the baseline subtree, so this already
      // produces the correct attribute order without a separate normalize step.
      xmlNodePtr bcopy = xmlDocCopyNode(bnode, modified, 1);
      if (bcopy) {
        xmlReplaceNode(mnode, bcopy);
        xmlFreeNode(mnode);
      }
    } else if (mnode->type == XML_TEXT_NODE) {
      // Revert text content to baseline.
      xmlChar *bval = xmlNodeGetContent(bnode);
      if (bval) {
        xmlNodeSetContent(mnode, bval);
        xmlFree(bval);
      }
    }

    xmlXPathFreeObject(bobj);
  }

  for (int i = 0; i < count; i++)
    xmlFree(paths[i]);
  free(paths);
  return 0;
}

// elem_matches_baseline returns non-zero if mod_child corresponds to
// baseline_child using the same identity rules as build_identity_path:
//   1. Any identity attribute (@id, @sceneID) that both share must be equal.
//   2. If both carry a @key, those must be equal.
//   3. Otherwise the tag names must match (anonymous structural wrappers).
static int elem_matches_baseline(xmlNodePtr mod_child,
                                 xmlNodePtr baseline_child) {
  if (mod_child->type != XML_ELEMENT_NODE ||
      baseline_child->type != XML_ELEMENT_NODE)
    return 0;
  if (!xmlStrEqual(mod_child->name, baseline_child->name))
    return 0;

  for (int k = 0; identity_attr_names[k]; k++) {
    xmlChar *bid = get_node_attr(baseline_child, identity_attr_names[k]);
    xmlChar *mid = get_node_attr(mod_child, identity_attr_names[k]);
    int either = (bid || mid);
    int match = (bid && mid && xmlStrEqual(bid, mid));
    if (bid) xmlFree(bid);
    if (mid) xmlFree(mid);
    if (either)
      return match;
  }

  xmlChar *bkey = get_node_attr(baseline_child, "key");
  xmlChar *mkey = get_node_attr(mod_child, "key");
  if (bkey || mkey) {
    int match = (bkey && mkey && xmlStrEqual(bkey, mkey));
    if (bkey) xmlFree(bkey);
    if (mkey) xmlFree(mkey);
    return match;
  }

  return 1; // same tag, no identity attrs — treat as matching
}

// reorder_children_recursive reorders the element children of mod_parent to
// match the element-child order of baseline_parent, then recurses into each
// matched pair.  Non-element nodes (text, comments) are left in place.
// Elements present in modified but absent in baseline are moved to the end.
void reorder_children_recursive(xmlNodePtr baseline_parent,
                                xmlNodePtr mod_parent) {
  if (!baseline_parent || !mod_parent)
    return;

  // Collect element children of mod_parent into a flat array.
  int mod_count = 0;
  for (xmlNodePtr c = mod_parent->children; c; c = c->next)
    if (c->type == XML_ELEMENT_NODE)
      mod_count++;

  if (mod_count == 0)
    return;

  xmlNodePtr *mod_elems = (xmlNodePtr *)malloc(
      (size_t)mod_count * sizeof(xmlNodePtr));
  int *matched = (int *)calloc((size_t)mod_count, sizeof(int));
  if (!mod_elems || !matched) {
    free(mod_elems);
    free(matched);
    return;
  }

  int i = 0;
  for (xmlNodePtr c = mod_parent->children; c; c = c->next)
    if (c->type == XML_ELEMENT_NODE)
      mod_elems[i++] = c;

  // Detach all element children from mod_parent, preserving non-elements.
  // We rebuild the element insertion order by appending to a sentinel tail.
  // Non-elements are not touched — they stay linked to mod_parent as-is.
  for (int j = 0; j < mod_count; j++)
    xmlUnlinkNode(mod_elems[j]);

  // Re-insert in baseline order.
  for (xmlNodePtr bc = baseline_parent->children; bc; bc = bc->next) {
    if (bc->type != XML_ELEMENT_NODE)
      continue;
    for (int j = 0; j < mod_count; j++) {
      if (!matched[j] && elem_matches_baseline(mod_elems[j], bc)) {
        xmlAddChild(mod_parent, mod_elems[j]);
        matched[j] = 1;
        break;
      }
    }
  }

  // Append elements present in modified but absent in baseline (new additions).
  for (int j = 0; j < mod_count; j++)
    if (!matched[j])
      xmlAddChild(mod_parent, mod_elems[j]);

  // Recurse into matched pairs.
  for (xmlNodePtr bc = baseline_parent->children; bc; bc = bc->next) {
    if (bc->type != XML_ELEMENT_NODE)
      continue;
    // Find the mod counterpart we just re-inserted.
    for (xmlNodePtr mc = mod_parent->children; mc; mc = mc->next) {
      if (mc->type == XML_ELEMENT_NODE && elem_matches_baseline(mc, bc)) {
        reorder_children_recursive(bc, mc);
        break;
      }
    }
  }

  free(mod_elems);
  free(matched);
}

// storyboard_revert applies ignore_xpaths to revert unimportant changes in
// modified_file back to their baseline_file values, writing the cleaned result
// to output_file. If reorder is non-zero the element children of every node
// are also reordered to match the baseline document order.
// Returns 0 on success, 1 on parse/write failure.
int storyboard_revert(const char *baseline_file, const char *modified_file,
                      const char **ignore_xpaths, int n,
                      const char *output_file, int reorder) {
  LIBXML_TEST_VERSION

  xmlDocPtr baseline = xmlReadFile(baseline_file, NULL, XML_PARSE_NONET);
  xmlDocPtr modified = xmlReadFile(modified_file, NULL, XML_PARSE_NONET);

  if (!baseline || !modified) {
    fprintf(stderr, "Error: Failed to parse storyboard files.\n");
    if (baseline)
      xmlFreeDoc(baseline);
    if (modified)
      xmlFreeDoc(modified);
    return 1;
  }

  for (int i = 0; i < n; i++) {
    if (apply_revert_xpath(baseline, modified, ignore_xpaths[i]) != 0) {
      fprintf(stderr, "Error: Failed to apply XPath expression: %s\n", ignore_xpaths[i]);
      xmlFreeDoc(baseline);
      xmlFreeDoc(modified);
      return 2;
    }
  }

  if (reorder) {
    xmlNodePtr broot = xmlDocGetRootElement(baseline);
    xmlNodePtr mroot = xmlDocGetRootElement(modified);
    if (broot && mroot)
      reorder_children_recursive(broot, mroot);
  }

  int rc = xmlSaveFile(output_file, modified);

  xmlFreeDoc(baseline);
  xmlFreeDoc(modified);

  return rc < 0 ? 1 : 0;
}
