package etcd

import (
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/config"
	"github.com/sirupsen/logrus"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/server/v3/embed"
	"go.etcd.io/etcd/server/v3/etcdserver/api/v3client"
)

type EtcdKV struct {
	Client    *clientv3.Client
	etcd      *embed.Etcd
	closeOnce sync.Once
}

func NewEmbededEtcdKV(etcdCfg *config.Etcd) (*EtcdKV, error) {
	cfg := embed.NewConfig()

	cfg.Dir = "default.etcd"

	cfg.InitialCluster = etcdCfg.InitialCluster

	cfg.InitialClusterToken = "shazam-etcd-cluster"

	cfg.ClusterState = embed.ClusterStateFlagNew

	cfg.LogLevel = "info"

	etcd, err := embed.StartEtcd(cfg)
	if err != nil {
		return nil, err
	}

	select {
	case <-etcd.Server.ReadyNotify():
		logrus.Info("Server is ready!")
	case <-time.After(60 * time.Second):
		etcd.Server.Stop() // trigger a shutdown
		logrus.Info("Server took too long to start!")
	}

	client := v3client.New(etcd.Server)

	return &EtcdKV{
		Client: client,
		etcd:   etcd,
	}, nil
}

func (e *EtcdKV) Close() error {
	e.closeOnce.Do(func() {
		e.etcd.Close()
	})

	return nil
}
