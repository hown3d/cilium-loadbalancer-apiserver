# Setup HA k3s in STACKIT Cloud

```bash
stackit network create --name cilium-lb --ipv4-prefix 10.0.0.0/24 --ipv4-dns-name-servers 1.1.1.1
stackit network-interface create --network-id <NET_ID> --name vip --ipv4=10.0.0.80
stackit network-interface create --network-id <NET_ID> --name cilium-lb-1 --ipv4=10.0.0.3 --allowed-addresses=10.0.0.80/32,192.168.0.0/16
stackit network-interface create --network-id <NET_ID> --name cilium-lb-2 --ipv4=10.0.0.4 --allowed-addresses=10.0.0.80/32,192.168.0.0/16
stackit network-interface create --network-id <NET_ID> --name cilium-lb-3 --ipv4=10.0.0.5 --allowed-addresses=10.0.0.80/32,192.168.0.0/16
stackit public-ip create --associated-resource-id <VIP_NIC_ID>

# create servers and attach to the previously created nics (not VIP nic)

# on server cilium-lb-1
$ curl -sfL https://get.k3s.io | sh -s - server --cluster-init --disable-network-policy --flannel-backend=none --disable=servicelb,traefik
$ cat /var/lib/rancher/k3s/server/node-token

# on server cilium-lb-2 and cilium-lb-3
$ export K3S_TOKEN=<TOKEN> 
$ curl -sfL https://get.k3s.io | sh -s - server --server https://10.0.0.80:6443 --disable-network-policy --flannel-backend=none --disable=servicelb,traefik
```

When installing cilium use the helm-values [/helm/k3s-values.yaml](../helm/k3s-values.yaml) for installing.
Afterwards go on with README.md as in local kind cluster.
