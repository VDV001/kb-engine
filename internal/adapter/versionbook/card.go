package versionbook

import (
	"context"
	"slices"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

// FileCard presents the chosen file with the same version marks as Artifacts.
func (d *Desk) FileCard(ctx context.Context, src *localfiles.Source, index *filesearch.Service, path string) (domain.FileCard, error) {
	if src == nil {
		return domain.FileCard{}, filesearch.ErrNotAllowed
	}
	card, err := src.DescribeFile(path)
	if err != nil {
		return domain.FileCard{}, err
	}
	card.Index = index.FileIndexState(card)
	switch card.Format {
	case "docx", "pdf", "pptx", "xlsx":
		card.Version, err = d.fileVersion(ctx, src, card)
	}
	return card, err
}

func (d *Desk) fileVersion(ctx context.Context, src *localfiles.Source, card domain.FileCard) (domain.FileVersion, error) {
	families, err := d.collect(ctx, src, false)
	if err != nil {
		return domain.FileVersion{}, err
	}
	for _, family := range d.withMarks(families) {
		for i, version := range family.Versions {
			if version.Path != card.Ref.Path && !slices.Contains(version.Dups, card.Ref.Path) {
				continue
			}
			// A cached version mark refers to the old content after replacement.
			if version.hash != "" && !strings.EqualFold(version.hash, card.Ref.Revision) {
				return domain.FileVersion{}, nil
			}
			return domain.FileVersion{Family: family.Name, Number: i + 1, Current: version.Current}, nil
		}
	}
	return domain.FileVersion{}, nil
}
