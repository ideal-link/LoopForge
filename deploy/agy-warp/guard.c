// Linux amd64. Keep AGY and its children on the dedicated HTTP/SOCKS proxy.
// This guards accidental direct connections, not hostile code racing connect().
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <poll.h>
#include <signal.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <sys/wait.h>
#include <unistd.h>

#define PROXY "172.19.0.1"
#define PORT 41080
#define URL "http://" PROXY ":41080"
#define LOAD(field) BPF_STMT(BPF_LD|BPF_W|BPF_ABS,offsetof(struct seccomp_data,field))
#define EQ(v,yes,no) BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K,v,yes,no)
#define RET(v) BPF_STMT(BPF_RET|BPF_K,v)
#define DENY RET(SECCOMP_RET_ERRNO|EACCES)
static void fail(const char *op){perror(op);exit(125);}
static int install_filter(void){
    struct sock_filter rules[]={
        LOAD(arch), EQ(AUDIT_ARCH_X86_64,1,0), DENY,
        LOAD(nr), EQ(SYS_connect,0,1), RET(SECCOMP_RET_USER_NOTIF),
        EQ(SYS_io_uring_setup,0,1), DENY,
        EQ(SYS_socket,1,0), RET(SECCOMP_RET_ALLOW),
        LOAD(args[0]), EQ(AF_UNIX,0,1), RET(SECCOMP_RET_ALLOW),
        EQ(AF_INET,2,0), EQ(AF_INET6,1,0), DENY,
        LOAD(args[1]), BPF_STMT(BPF_ALU|BPF_AND|BPF_K,15),
        EQ(SOCK_STREAM,1,0), DENY, RET(SECCOMP_RET_ALLOW)
    };
    struct sock_fprog p={sizeof(rules)/sizeof(*rules),rules};
    if(prctl(PR_SET_NO_NEW_PRIVS,1,0,0,0))fail("AGY no_new_privs");
    int fd=syscall(SYS_seccomp,SECCOMP_SET_MODE_FILTER,SECCOMP_FILTER_FLAG_NEW_LISTENER,&p);
    if(fd<0)fail("AGY network filter");
    return fd;
}
static int allowed(struct seccomp_notif *n){
    struct sockaddr_storage sa={0};
    size_t len=n->data.args[2];
    if(len<sizeof(sa_family_t)||len>sizeof(sa))return 0;
    struct iovec local={&sa,len},remote={(void*)n->data.args[1],len};
    if(process_vm_readv(n->pid,&local,1,&remote,1,0)!=(ssize_t)len)return 0;
    if(sa.ss_family==AF_UNIX)return 1;
    if(sa.ss_family==AF_INET6){
        struct sockaddr_in6 *v6=(void*)&sa;
        return len>=sizeof(*v6)&&IN6_IS_ADDR_LOOPBACK(&v6->sin6_addr)&&ntohs(v6->sin6_port)!=53;
    }
    if(sa.ss_family!=AF_INET||len<sizeof(struct sockaddr_in))return 0;
    struct sockaddr_in *v4=(void*)&sa;
    unsigned port=ntohs(v4->sin_port),ip=v4->sin_addr.s_addr;
    if(ip==inet_addr(PROXY)&&port==PORT)return 1;
    if(ip==htonl(INADDR_LOOPBACK)&&port!=53)return 1;
    // Only the specific internal MCP relay supplied for this call.
    const char *relay=getenv("LF_AGY_MCP_RELAY");
    char target[48];
    snprintf(target,sizeof target,"%s:%u",inet_ntoa(v4->sin_addr),port);
    return (ntohl(ip)>>16)==0xac13 && relay && strcmp(target,relay)==0;
}
static volatile sig_atomic_t child;
static void forward(int sig){if(child>0)kill(child,sig);}
int main(int argc,char **argv){
    (void)argc;
    const char *keys[]={"http_proxy","https_proxy","HTTP_PROXY","HTTPS_PROXY","all_proxy","ALL_PROXY",NULL};
    for(int i=0;keys[i];i++)if(setenv(keys[i],URL,1))fail("AGY proxy");
    const char *bypass="localhost,127.0.0.1,::1,172.19.0.0/16";
    if(setenv("NO_PROXY",bypass,1)||setenv("no_proxy",bypass,1)||setenv("AGY_CLI_DISABLE_AUTO_UPDATE","true",1))fail("AGY environment");
    int fd=install_filter();
    pid_t parent=getpid(),pid=fork();
    if(pid<0)fail("AGY fork");
    if(pid==0){
        close(fd);
        if(prctl(PR_SET_PDEATHSIG,SIGKILL)||getppid()!=parent)_exit(125);
#ifdef LOOPFORGE_AGY_SHELL
        execv("/bin/sh",argv);
#else
        // Docker workspaces use the read-only, platform-mounted CLI directory.
        char path[4096];
        ssize_t size=readlink("/proc/self/exe",path,sizeof path-1);
        if(size<=0||size>=(ssize_t)sizeof path-1)fail("AGY launcher path");
        path[size]=0;
        char *file=strrchr(path,'/');
        if(!file||file-path>4000)fail("AGY launcher path");
        strcpy(file+1,"agy.native");
        execv(path,argv);
#endif
        fail("AGY binary");
    }
    child=pid;
    signal(SIGTERM,forward);signal(SIGINT,forward);signal(SIGHUP,forward);
    int pidfd=syscall(SYS_pidfd_open,pid,0);
    if(pidfd<0)fail("AGY pidfd");
    struct pollfd fds[]={{fd,POLLIN,0},{pidfd,POLLIN,0}};
    for(;;){
        if(poll(fds,2,-1)<0){if(errno==EINTR)continue;fail("AGY poll");}
        if(fds[1].revents)break;
        if(!(fds[0].revents&POLLIN))continue;
        struct seccomp_notif req={0};
        if(ioctl(fd,SECCOMP_IOCTL_NOTIF_RECV,&req)<0){
            if(errno==EINTR||errno==ENOENT)continue;
            fail("AGY connect check");
        }
        struct seccomp_notif_resp resp={.id=req.id};
        if(allowed(&req))resp.flags=SECCOMP_USER_NOTIF_FLAG_CONTINUE;
        else resp.error=-EACCES;
        if(ioctl(fd,SECCOMP_IOCTL_NOTIF_SEND,&resp)<0&&errno!=ENOENT)fail("AGY connect decision");
    }
    int status;
    while(waitpid(pid,&status,0)<0)if(errno!=EINTR)fail("AGY wait");
    return WIFEXITED(status)?WEXITSTATUS(status):128+WTERMSIG(status);
}
