# Lab: Kubernetes API Server HA with Cilium L2 Announcements

In this lab, we leverage **Cilium’s L2 Announcement** capabilities to manage a Virtual IP (VIP) for the API Server, ensuring traffic is always routed to a healthy control-plane node without the need for an external load balancer.

---

## Architecture Overview

The setup utilizes Cilium to handle North-South traffic within the local Docker network using the following components:

* **Virtual IP (VIP):** `172.18.0.200` serves as the single entry point for the Kubernetes API.
* **L2 Announcements:** Cilium responds to ARP requests for the VIP. It maps the VIP to the MAC address of the current "Leader" node.
* **Health-Based Routing:** Cilium monitors the endpoints of the `kubernetes-api-external` service. Only nodes with a healthy, running API server are eligible to become the leader.
* **Leader Election:** Cilium utilizes **Kubernetes Leases**. If the leader node becomes unreachable or the Cilium pod crashes, the lease expires, and a new node is elected. The ARP table in the network is then updated with the new leader's MAC address.

---

## Get started

### Setup the environment

```bash
kind create cluster --config kind.yaml
```

```bash
# install cilium
helm upgrade --install cilium cilium/cilium  \
         --namespace kube-system \
         --values helm/values.yaml \
         --values helm/kind-values.yaml
```

```bash
kubectl apply -f expose.yaml 
kubectl apply -f announcement-policy.yaml
```

Start endpointslice-controller

```bash
skaffold run
```

### Demonstrate a Failover

To see the HA mechanism in action, you can simulate a failure of the current leader node.

**Step A: Identify the current leader**
Check which node currently holds the lease for the L2 announcement:

```bash
kubectl get leases -n kube-system cilium-l2announce-kube-system-kubernetes-api-external

```

**Step B: Monitor the VIP**
In a separate terminal, start a container in the kind network that continuous curl to the VIP:

```bash
docker run -ti --network kind nicolaka/netshoot
# in container
watch -n1 "ip neigh; curl -k --retry 5 https://172.18.0.200:443/healthz"

```

**Step C: Trigger Failover**
Since we are using **Kind**, you can simulate a node crash by stopping the Docker container of the leader node:

```bash
docker stop <leader-node-name>

```

**Step D: Observe Recovery**
You will notice a brief pause in connectivity. Cilium will detect the loss of the lease, elect a new leader among the remaining control-plane nodes, and broadcast a **Gratuitous ARP** to update the network. Connectivity to the VIP should resume automatically.

---

### 2. Inspecting ARP Messages

To verify that Cilium is correctly broadcasting the MAC address changes, you can inspect the network traffic from a "third-party" perspective (e.g., another container on the same Docker bridge).

**Option A: Using `tcpdump` from a sidecar container**
Run a temporary container on the same network as your Kind cluster:

```bash
docker run --rm -it --net=kind nicolaka/netshoo tcpdump -i eth0 arp host 172.18.0.200

```

**What to look for:**
When a failover occurs, you will see an ARP "Reply" or "Announcement" where the IP `172.18.0.200` is suddenly claimed by a different MAC address:

> `REPLY 172.18.0.200 is-at 02:42:ac:12:00:03` (New Leader)

---

## Deploying in the cloud

* [STACKIT](/docs/cloud.md)
