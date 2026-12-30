package server

import (
	"context"
	"reflect"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// tagsTools are the tools over tag keys, virtual tags and the tag policy.
func (h *handlers) tagsTools() []toolDef {
	return []toolDef{
		{
			name: "list_virtual_tags", title: "List virtual tags", command: "virtual-tag list", summary: "List a workspace's virtual tags",
			capability: costnative.APITokenCapabilityViewTags, page: shortPage,
			description: "List a workspace's virtual tags, each a key whose values rules derive from costs, or one by its ID.",
			columns:     []string{"key", "id", "description", "providerTagKeys", "defaultValue"},
			readsOne:    "virtual_tag_id",
			call:        list(h, h.listVirtualTags),
		},
		{
			name: "preview_virtual_tag", title: "Preview virtual tag", command: "virtual-tag preview", summary: "Group cost by a virtual tag before saving it",
			capability:  costnative.APITokenCapabilityManageTags,
			alsoNeeds:   " and viewCosts",
			description: "Group a workspace's cost by an unsaved virtual tag over a window, 30 days to today by default, and return the cost each value would carry, largest first, and per rule what its filter matches; cost nothing matches is under the empty value. Saves nothing.",
			example:     args{"key": "team"},
			call:        tool(h.previewVirtualTag),
		},
		{
			name: "create_virtual_tag", title: "Create virtual tag", command: "virtual-tag create", summary: "Create a virtual tag", effect: creates, changes: "virtual tags",
			capability:  costnative.APITokenCapabilityManageTags,
			description: "Create a virtual tag in a workspace, the definition preview_virtual_tag takes: a key whose value comes from provider tag keys, then rules, then default_value.",
			call:        tool(h.createVirtualTag),
		},
		{
			name: "update_virtual_tag", title: "Update virtual tag", command: "virtual-tag update", summary: "Change a virtual tag", effect: updates, changes: "virtual tags",
			capability:  costnative.APITokenCapabilityManageTags,
			description: "Change a virtual tag, as list_virtual_tags names it: its key, description, default value or provider tag keys, or more rules after its own. Only the fields given change; adding rules keeps every rule the tag has, which reads the tag first and needs viewTags (“View tags”) too.",
			call:        tool(h.updateVirtualTag),
		},
		{
			name: "list_tag_keys", title: "List tag keys", command: "tag-key list", summary: "List the tag keys on the organization's costs",
			capability: costnative.APITokenCapabilityViewOrganization, scope: ofOrganization, page: shortPage,
			description: "List the tag keys the organization's costs carry. An organization token's read.",
			columns:     []string{"key", "id", "providers", "visibility", "isRestricted", "lastSeenAt"},
			call:        list(h, h.listTagKeys),
		},
		{
			name: "get_tag_policy", title: "Get tag policy", command: "workspace get-tag-policy", summary: "Show the tags a workspace's cost must carry",
			capability: costnative.APITokenCapabilityViewTags,
			description: "Read a workspace's tag policy: the tag keys cost rows must carry, and the values each may take, per provider and account. " +
				"Cost with another value counts as missing the key. Null values mean the key is restricted and this token may not read them.",
			call: tool(h.getTagPolicy),
		},
	}
}

// VirtualTagDefinition is a virtual tag's key and the branches that derive its value, as a preview,
// a create or an update takes them.
type VirtualTagDefinition struct {
	Key             string                `json:"key" jsonschema:"the tag key reports group by"`
	ProviderTagKeys []string              `json:"provider_tag_keys,omitempty" jsonschema:"provider tag keys read first, in order, such as team and Team"`
	Rules           []VirtualTagRuleArg   `json:"rules,omitempty" jsonschema:"tried in order after the keys: the first whose filter matches gives its value"`
	ValueMappings   []VirtualTagSpellings `json:"value_mappings,omitempty" jsonschema:"spellings, compared without case, read as one value"`
}

// VirtualTagRuleArg gives Value to every cost its filter matches.
type VirtualTagRuleArg struct {
	Value  string `json:"value" jsonschema:"the value it gives"`
	Filter string `json:"filter" jsonschema:"a cost filter (CQL), such as costs.provider = 'aws'"`
}

// VirtualTagSpellings reads each spelling as Value.
type VirtualTagSpellings struct {
	Spellings []string `json:"spellings" jsonschema:"the spellings"`
	Value     string   `json:"value" jsonschema:"the value they read as"`
}

func tagRules(rules []VirtualTagRuleArg) []costnative.VirtualTagRuleRequest {
	if rules == nil {
		return nil
	}
	return mapped(rules, func(r VirtualTagRuleArg) costnative.VirtualTagRuleRequest {
		return costnative.VirtualTagRuleRequest(r)
	})
}

func (d VirtualTagDefinition) valueMappings() *[]costnative.VirtualTagValueMappingRequest {
	if d.ValueMappings == nil {
		return nil
	}
	return costnative.Ptr(mapped(d.ValueMappings, func(m VirtualTagSpellings) costnative.VirtualTagValueMappingRequest {
		return costnative.VirtualTagValueMappingRequest{Spellings: m.Spellings, Value: m.Value}
	}))
}

type PreviewVirtualTagInput struct {
	VirtualTagDefinition
	Dates
	WorkspaceArg
}

func (h *handlers) previewVirtualTag(ctx context.Context, in PreviewVirtualTagInput) (*costnative.VirtualTagPreview, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.PreviewVirtualTag(ctx, costnative.PreviewVirtualTagRequest{
		WorkspaceID: ws, Key: in.Key, ProviderTagKeys: optionalList(in.ProviderTagKeys), Rules: optionalList(tagRules(in.Rules)), ValueMappings: in.valueMappings(),
		StartDate: optionalText(in.StartDate), EndDate: optionalText(in.EndDate),
	})
}

type ListVirtualTagsInput struct {
	WorkspaceArg
	VirtualTagID string `json:"virtual_tag_id,omitempty" jsonschema:"only this virtual tag, whole; the other arguments do not apply"`
	PageArg
	LimitArg
}

func (h *handlers) listVirtualTags(ctx context.Context, in ListVirtualTagsInput) (Page[costnative.VirtualTag], error) {
	if in.VirtualTagID != "" {
		return one(h.client.GetVirtualTag(ctx, in.VirtualTagID))
	}
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return Page[costnative.VirtualTag]{}, err
	}
	return listed(h.client.ListVirtualTags(ctx, costnative.ListVirtualTagsParams{WorkspaceID: ws, Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

func (h *handlers) getTagPolicy(ctx context.Context, in WorkspaceArg) (*costnative.TagPolicy, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetTagPolicy(ctx, ws)
}

func (h *handlers) listTagKeys(ctx context.Context, in ListInput) (Page[costnative.TagKey], error) {
	return listed(h.client.ListTagKeys(ctx, costnative.ListTagKeysParams{Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(shortItems), pageSize)}))
}

type CreateVirtualTagInput struct {
	VirtualTagDefinition
	Description  string `json:"description,omitempty" jsonschema:"what the tag is for"`
	DefaultValue string `json:"default_value,omitempty" jsonschema:"the value of cost nothing else gives one"`
	WorkspaceArg
}

func (h *handlers) createVirtualTag(ctx context.Context, in CreateVirtualTagInput) (*costnative.VirtualTag, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.CreateVirtualTag(ctx, costnative.CreateVirtualTagRequest{
		WorkspaceID: ws, Key: in.Key, Description: optional(in.Description), DefaultValue: optional(in.DefaultValue),
		ProviderTagKeys: optionalList(in.ProviderTagKeys), Rules: optionalList(tagRules(in.Rules)), ValueMappings: in.valueMappings(),
	})
}

type UpdateVirtualTagInput struct {
	VirtualTagID    string              `json:"virtual_tag_id" jsonschema:"the tag to change, as list_virtual_tags names it"`
	Key             string              `json:"key,omitempty" jsonschema:"the tag's new key"`
	Description     string              `json:"description,omitempty" jsonschema:"what the tag is for"`
	DefaultValue    string              `json:"default_value,omitempty" jsonschema:"the value of cost nothing else gives one"`
	ProviderTagKeys []string            `json:"provider_tag_keys,omitempty" jsonschema:"provider tag keys read first, in order, replacing the tag's"`
	AddRules        []VirtualTagRuleArg `json:"add_rules,omitempty" jsonschema:"rules to try after the tag's own, in order"`
}

func (h *handlers) updateVirtualTag(ctx context.Context, in UpdateVirtualTagInput) (*costnative.VirtualTag, error) {
	body := costnative.UpdateVirtualTagRequest{
		Key: optional(in.Key), Description: setOrKeep(in.Description), DefaultValue: setOrKeep(in.DefaultValue), ProviderTagKeys: optionalList(in.ProviderTagKeys),
	}
	if reflect.ValueOf(body).IsZero() && len(in.AddRules) == 0 {
		return nil, errNothingToChange
	}
	var opts []costnative.RequestOption
	if len(in.AddRules) > 0 {
		// A rules list replaces the tag's, so it goes with every rule the tag holds, then the new
		// ones, under the version read: a tag changed in between is refused, not overwritten.
		current, err := h.client.GetVirtualTag(ctx, in.VirtualTagID)
		if err != nil {
			return nil, err
		}
		held := mapped(current.Rules, func(r costnative.VirtualTagRule) costnative.VirtualTagRuleRequest {
			return costnative.VirtualTagRuleRequest(r)
		})
		rules := append(held, tagRules(in.AddRules)...)
		body.Rules = &rules
		opts = append(opts, costnative.IfMatch(current.ETag))
	}
	return h.client.UpdateVirtualTag(ctx, in.VirtualTagID, body, opts...)
}
