package dnspub

import (
	"context"
	"fmt"
	"sync"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/libdns/libdns"
	"github.com/libdns/route53"
)

// route53Provider loads the AWS configuration as libdns/route53 will before
// it does: the module exits the process when that fails.
type route53Provider struct {
	*route53.Provider
	once sync.Once
	err  error
}

// ready is the error loading the configuration, once per provider.
func (p *route53Provider) ready(ctx context.Context) error {
	p.once.Do(func() {
		_, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(p.Region),
			awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(p.AccessKeyId, p.SecretAccessKey, "")))
		if err != nil {
			p.err = fmt.Errorf("dnspub: the AWS configuration: %w", err)
		}
	})
	return p.err
}

func (p *route53Provider) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	if err := p.ready(ctx); err != nil {
		return nil, err
	}
	return p.Provider.GetRecords(ctx, zone)
}

func (p *route53Provider) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	if err := p.ready(ctx); err != nil {
		return nil, err
	}
	return p.Provider.AppendRecords(ctx, zone, recs)
}

func (p *route53Provider) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	if err := p.ready(ctx); err != nil {
		return nil, err
	}
	return p.Provider.DeleteRecords(ctx, zone, recs)
}
