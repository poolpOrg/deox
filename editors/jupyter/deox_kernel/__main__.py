from ipykernel.kernelapp import IPKernelApp

from .kernel import DeoxKernel

IPKernelApp.launch_instance(kernel_class=DeoxKernel)
