package server

import (
	"context"
	"keywords-filter/pkg/filter"
	"keywords-filter/proto"
)

type FilterService interface {
	Validate(ctx context.Context, in *proto.FilterReq) (*proto.ValidateRes, error)
	FindAll(ctx context.Context, in *proto.FilterReq) (*proto.FindAllRes, error)
}

type filterService struct {
	filter filter.IFilter
}

func NewFilterService(f filter.IFilter) FilterService {
	return &filterService{filter: f}
}

func (s *filterService) Validate(_ context.Context, in *proto.FilterReq) (*proto.ValidateRes, error) {
	ok, word := s.filter.Validate(in.Text)
	return &proto.ValidateRes{Ok: ok, Keyword: word}, nil
}

func (s *filterService) FindAll(_ context.Context, in *proto.FilterReq) (*proto.FindAllRes, error) {
	words := s.filter.FindAll(in.Text)
	return &proto.FindAllRes{Keywords: words}, nil
}
