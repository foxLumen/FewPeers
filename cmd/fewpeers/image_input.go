package main

import (
	"context"
	"errors"
	"time"

	"fewpeers/internal/agent"
)

type imageSource interface {
	CheckImageInput(context.Context, agent.Target, string) error
}

func (b *bridge) ImageInputReady(parent context.Context, t agent.Target, project, root string) error {
	ctx, release, err := b.auth.watch(parent, t.CredentialSlot(), nil, linkSubject(t))
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if agent.IsAPI(t.Route) {
		return b.core.CheckImageInput(ctx, t)
	}
	source, ok := b.local.(imageSource)
	if !ok {
		return errors.New("无法核对助手的图片输入能力，请更换助手或移除图片")
	}
	folder, err := b.local.Folder(project, root)
	if err != nil {
		return err
	}
	return source.CheckImageInput(ctx, t, folder)
}
